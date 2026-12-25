package linters

import (
	"go/ast"
	"go/types"
	"maps"
	"reflect"
	"slices"

	"github.com/gostaticanalysis/comment"
	"github.com/gostaticanalysis/comment/passes/commentmap"
	"github.com/securego/gosec/v2"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"

	"github.com/golyze/golyze/internal/suppress"
)

// honorsComments: suppression comments that a linter reads by itself hide its
// findings in this run.
var honorsComments bool

// HonorComments sets whether suppression comments that linters read by
// themselves, such as #nosec, hide findings. Like Configure, which must come
// after it, it must not be called during a run.
func HonorComments(honor bool) {
	mu.Lock()
	defer mu.Unlock()
	if honorsComments == honor {
		return
	}
	honorsComments = honor
	for _, name := range suppress.Readers() {
		for _, l := range registry[name] {
			// Some build their analyzer with the answer, in Apply.
			l.configured = true
		}
	}
}

// readsComments makes analyzers of a linter that look for suppression comments
// in the syntax trees get trees without them unless they are honored.
func readsComments(linter string, analyzers ...*analysis.Analyzer) {
	for _, a := range analyzers {
		run := a.Run
		a.Run = func(pass *analysis.Pass) (any, error) {
			pass, _ = withoutComments(pass, linter)
			return run(pass)
		}
	}
}

// withoutComments returns the pass as it would be without the comments the
// linter honors, but for the letters that take their place, and the original of
// each file that was copied. Positions, types and facts are the same, and only
// the nodes on the way to a comment are copies: other analyzers read the
// originals at the same time.
func withoutComments(pass *analysis.Pass, linter string) (*analysis.Pass, map[*ast.File]*ast.File) {
	if honorsComments {
		return pass, nil
	}
	copied := map[ast.Node]ast.Node{}
	originals := map[*ast.File]*ast.File{}
	files := slices.Clone(pass.Files)
	for i, f := range files {
		if groups := suppress.Without(f, linter); len(groups) > 0 {
			files[i] = copyWith(f, groups, copied)
			originals[files[i]] = f
		}
	}
	if len(originals) == 0 {
		return pass, nil
	}
	p := *pass
	p.Files = files
	p.TypesInfo = infoFor(pass.TypesInfo, copied)
	p.ResultOf = maps.Clone(pass.ResultOf)
	if p.ResultOf[inspect.Analyzer] != nil {
		p.ResultOf[inspect.Analyzer] = inspector.New(files)
	}
	if p.ResultOf[commentmap.Analyzer] != nil {
		p.ResultOf[commentmap.Analyzer] = comment.New(pass.Fset, files)
	}
	return &p, originals
}

// copyWith copies a file with other nodes in place of some, such as comment
// groups, and records the copy of each node.
func copyWith[N interface {
	comparable
	ast.Node
}](f *ast.File, nodes map[N]N, copied map[ast.Node]ast.Node) *ast.File {
	for from, to := range nodes {
		copied[from] = to
	}
	// The nodes that hold one of them, and those around them.
	holders := map[ast.Node]bool{f: true}
	var stack []ast.Node
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		from, ok := n.(N)
		if ok {
			_, ok = nodes[from]
		}
		if ok {
			for _, holder := range stack[:len(stack)-1] {
				holders[holder] = true
			}
		}
		return true
	})
	var copyOf func(n ast.Node) ast.Node
	copyOf = func(n ast.Node) ast.Node {
		if c := copied[n]; c != nil {
			return c
		}
		if !holders[n] {
			return n
		}
		c := reflect.New(reflect.TypeOf(n).Elem())
		c.Elem().Set(reflect.ValueOf(n).Elem())
		copied[n] = c.Interface().(ast.Node)
		for _, field := range c.Elem().Fields() {
			switch field.Kind() {
			case reflect.Pointer, reflect.Interface:
				replaceNode(field, copyOf)
			case reflect.Slice:
				if field.Len() == 0 {
					continue
				}
				list := reflect.MakeSlice(field.Type(), field.Len(), field.Len())
				reflect.Copy(list, field)
				for i := range list.Len() {
					replaceNode(list.Index(i), copyOf)
				}
				field.Set(list)
			}
		}
		return copied[n]
	}
	return copyOf(f).(*ast.File)
}

func replaceNode(v reflect.Value, copyOf func(ast.Node) ast.Node) {
	if v.IsNil() {
		return
	}
	// *ast.Scope and *ast.Object are no nodes; they stay as they are.
	if n, ok := v.Interface().(ast.Node); ok {
		if c := copyOf(n); c != n {
			v.Set(reflect.ValueOf(c))
		}
	}
}

// infoFor adds the copies of nodes to the information about their originals.
func infoFor(info *types.Info, copied map[ast.Node]ast.Node) *types.Info {
	out := *info
	out.Types = withCopies(info.Types, copied)
	out.Instances = withCopies(info.Instances, copied)
	out.Defs = withCopies(info.Defs, copied)
	out.Uses = withCopies(info.Uses, copied)
	out.Implicits = withCopies(info.Implicits, copied)
	out.Selections = withCopies(info.Selections, copied)
	out.Scopes = withCopies(info.Scopes, copied)
	out.FileVersions = withCopies(info.FileVersions, copied)
	return &out
}

func withCopies[N interface {
	comparable
	ast.Node
}, V any](of map[N]V, copied map[ast.Node]ast.Node) map[N]V {
	var out map[N]V
	for from, to := range copied {
		node, ok := from.(N)
		if !ok {
			continue
		}
		if v, ok := of[node]; ok {
			if out == nil {
				out = maps.Clone(of)
			}
			out[to.(N)] = v
		}
	}
	if out == nil {
		return of
	}
	return out
}

// gosecRunConfig is the configuration gosec runs with. Its option nosec makes
// it take no notice of the comments.
func gosecRunConfig() gosec.Config {
	if honorsComments {
		return gosecSettings.config
	}
	conf := maps.Clone(gosecSettings.config)
	globals, _ := conf[gosec.Globals].(map[gosec.GlobalOption]string)
	globals = maps.Clone(globals)
	if globals == nil {
		globals = map[gosec.GlobalOption]string{}
	}
	globals[gosec.Nosec] = "true"
	conf[gosec.Globals] = globals
	return conf
}

// GosecHonors says whether the options of gosec let a comment of its own count
// in a run that honors them.
func GosecHonors(f suppress.Foreign) bool {
	on := func(option gosec.GlobalOption) bool {
		enabled, _ := gosecSettings.config.IsGlobalEnabled(option)
		return enabled
	}
	return !on(gosec.Nosec) && (f.Justified || !on(gosec.NoSecRequireJustification)) && (len(f.Names) > 0 || !on(gosec.NoSecRequireRules))
}

// ForeignGosecTags are the tags of the comments that golyze/foreign-suppression
// reports, by the options that the rules of gosec have in a file: #nosec always,
// since they can turn it off or have another in its place.
func ForeignGosecTags(options ...map[string]any) []string {
	tags := []string{suppress.GosecTag}
	for _, o := range options {
		config, ok := o["config"]
		if !ok {
			continue
		}
		// The engine reports an option that cannot be read.
		conf, err := gosecConfig(config)
		if err != nil {
			continue
		}
		for _, tag := range gosecTags(conf) {
			// The option nosec is a tag or whether to disregard the comments.
			if tag != "#true" && tag != "#enabled" && !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
	}
	return tags
}

// GosecTags are the tags that gosec looks for in this run, for
// suppress.ParseForeign.
func GosecTags() []string { return gosecTags(gosecSettings.config) }

func gosecTags(conf gosec.Config) []string {
	var tags []string
	for _, option := range []gosec.GlobalOption{gosec.Nosec, gosec.NoSecAlternative} {
		if tag, err := conf.GetGlobal(option); err == nil {
			tags = append(tags, gosec.NoSecTag(tag))
		} else if option == gosec.Nosec {
			tags = append(tags, gosec.NoSecTag(string(gosec.Nosec)))
		}
	}
	return tags
}
