package linters

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	_ "github.com/go-critic/go-critic/checkers"
	gocriticlinter "github.com/go-critic/go-critic/linter"
	"github.com/golyze/golyze/internal/third_party/gocritic"
	"golang.org/x/tools/go/analysis"
)

func init() { register(gocriticLinter()) }

// embeddedGocritic lists the checkers go-critic builds from its embedded
// ruleguard rules. Loading those rules takes over 100 ms, so they are loaded
// on the first run of one of them, and the names, tags and summaries a
// registry needs are listed here; a test compares the list to the library.
var embeddedGocritic = []struct{ name, tags, summary string }{
	{"argOrder", "diagnostic", "Detects suspicious arguments order"},
	{"assignOp", "style", "Detects assignments that can be simplified by using assignment operators"},
	{"badCall", "diagnostic", "Detects suspicious function calls"},
	{"badLock", "diagnostic experimental", "Detects suspicious mutex lock/unlock operations"},
	{"badSorting", "diagnostic experimental", "Detects bad usage of sort package"},
	{"badSyncOnceFunc", "diagnostic experimental", "Detects bad usage of sync.OnceFunc"},
	{"deferUnlambda", "style experimental", "Detects deferred function literals that can be simplified"},
	{"dupArg", "diagnostic", "Detects suspicious duplicated arguments"},
	{"dynamicFmtString", "diagnostic experimental", "Detects suspicious formatting strings usage"},
	{"emptyDecl", "diagnostic experimental", "Detects suspicious empty declarations blocks"},
	{"emptyStringTest", "style experimental", "Detects empty string checks that can be written more idiomatically"},
	{"equalFold", "performance experimental", "Detects unoptimal strings/bytes case-insensitive comparison"},
	{"exposedSyncMutex", "style experimental", "Detects exposed methods from sync.Mutex and sync.RWMutex"},
	{"externalErrorReassign", "diagnostic experimental", "Detects suspicious reassignment of error from another package"},
	{"flagDeref", "diagnostic", "Detects immediate dereferencing of `flag` package pointers"},
	{"httpNoBody", "style experimental", "Detects nil usages in http.NewRequest calls, suggesting http.NoBody as an alternative"},
	{"indexAlloc", "performance", "Detects strings.Index calls that may cause unwanted allocs"},
	{"offBy1", "diagnostic", "Detects various off-by-one kind of errors"},
	{"preferDecodeRune", "performance experimental", "Detects expressions like []rune(s)[0] that may cause unwanted rune slice allocation"},
	{"preferFilepathJoin", "style experimental", "Detects concatenation with os.PathSeparator which can be replaced with filepath.Join"},
	{"preferFprint", "performance experimental", "Detects fmt.Sprint(f/ln) calls which can be replaced with fmt.Fprint(f/ln)"},
	{"preferStringWriter", "performance experimental", "Detects w.Write or io.WriteString calls which can be replaced with w.WriteString"},
	{"preferWriteByte", "performance experimental opinionated", "Detects WriteRune calls with rune literal argument that is single byte and reports to use WriteByte instead"},
	{"redundantSprint", "style experimental", "Detects redundant fmt.Sprint calls"},
	{"regexpMust", "style", "Detects `regexp.Compile*` that can be replaced with `regexp.MustCompile*`"},
	{"returnAfterHttpError", "diagnostic experimental", "Detects suspicious http.Error call without following return"},
	{"sliceClear", "performance experimental", "Detects slice clear loops, suggests an idiom that is recognized by the Go compiler"},
	{"sloppyLen", "diagnostic", "Detects usage of `len` when result is obvious or doesn't make sense"},
	{"sprintfQuotedString", "diagnostic experimental", "Detects manually quoted \"%s\" directives that can be replaced with %q or %#q"},
	{"stringConcatSimplify", "style experimental", "Detects string concat operations that can be simplified"},
	{"stringXbytes", "performance", "Detects redundant conversions between string and []byte"},
	{"stringsCompare", "style experimental", "Detects strings.Compare usage"},
	{"switchTrue", "style", "Detects switch-over-bool statements that use explicit `true` tag value"},
	{"syncMapLoadAndDelete", "diagnostic experimental", "Detects sync.Map load+delete operations that can be replaced with LoadAndDelete"},
	{"timeExprSimplify", "style experimental", "Detects manual conversion to milli- or microseconds"},
	{"uncheckedInlineErr", "diagnostic experimental", "Detects unchecked errors in if statements"},
	{"unslice", "style", "Detects slice expressions that can be simplified to sliced expression itself"},
	{"valSwap", "style", "Detects value swapping code that are not using parallel assignment"},
	{"wrapperFunc", "style", "Detects function calls that can be replaced with convenience wrappers"},
	{"yodaStyleExpr", "style experimental", "Detects Yoda style expressions and suggests to replace them"},
	{"zeroByteRepeat", "performance", "Detects bytes.Repeat with 0 value"},
}

var gocriticSizes = types.SizesFor("gc", runtime.GOARCH)

// SetStdExport gives gocritic's rules the export data of the standard
// library, so that loading them does not type-check it from source.
func SetStdExport(f func(path string) []byte) { gocritic.SetStdExport(f) }

// gocriticDefault is golangci-lint's choice of default checkers: those
// without the experimental, opinionated, performance and security tags.
func gocriticDefault(tags []string) bool {
	return !slices.ContainsFunc(tags, func(t string) bool {
		return t == gocriticlinter.ExperimentalTag || t == gocriticlinter.OpinionatedTag ||
			t == gocriticlinter.PerformanceTag || t == gocriticlinter.SecurityTag
	})
}

var goVersionTrim = regexp.MustCompile(`(\d\.\d+)(?:\.\d+|[a-z]+\d)`)

// trimGoVersion cuts a go.mod version such as 1.22.3 to 1.22, as
// golangci-lint hands it to gocritic and revive.
func trimGoVersion(v string) string {
	if m := goVersionTrim.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return v
}

func passGoVersion(pass *analysis.Pass) string {
	if pass.Module == nil {
		return ""
	}
	return trimGoVersion(pass.Module.GoVersion)
}

func gocriticLinter() *Linter {
	type entry struct {
		name, summary, doc string
		def                bool
	}
	var entries []entry
	for _, info := range gocriticlinter.GetCheckersInfo() {
		doc := info.Summary
		for _, part := range []struct{ label, text string }{{"", info.Details}, {"Before:", info.Before}, {"After:", info.After}, {"", info.Note}} {
			switch {
			// ruleguard has "N/A" for both examples.
			case part.text == "" || part.text == "N/A":
			case part.label == "":
				doc += "\n\n" + part.text
			default:
				doc += "\n\n" + part.label + "\n\n    " + strings.ReplaceAll(part.text, "\n", "\n    ")
			}
		}
		entries = append(entries, entry{info.Name, info.Summary, doc, gocriticDefault(info.Tags)})
	}
	for _, e := range embeddedGocritic {
		entries = append(entries, entry{e.name, e.summary, e.summary, gocriticDefault(strings.Fields(e.tags))})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	l := &Linter{Name: "gocritic", Independent: true}
	for _, e := range entries {
		c := &Check{
			Name:         e.name,
			Analyzer:     gocriticAnalyzer(e.name, e.doc),
			Default:      e.def,
			IgnoresGoMod: e.name == "stringsCompare", // the others were not checked
			Doc:          e.summary,
		}
		if e.name == "ruleguard" {
			c.Reads = func(_ string, options map[string]any) []Read { return globReads(c, options) }
		}
		l.Checks = append(l.Checks, c)
	}
	l.Declare = func() map[string][]Option {
		out := map[string][]Option{}
		// The embedded checkers, not registered yet, have no parameters.
		for _, info := range gocriticlinter.GetCheckersInfo() {
			for _, name := range slices.Sorted(maps.Keys(info.Params)) {
				out[info.Name] = append(out[info.Name], gocriticOption(name, info.Params[name]))
			}
		}
		return out
	}
	return l
}

// globReads lists what the options of c with Globs name.
func globReads(c *Check, options map[string]any) []Read {
	var out []Read
	for _, name := range slices.Sorted(maps.Keys(options)) {
		o, _ := c.Option(name)
		value, _ := options[name].(string)
		if !o.Globs {
			continue
		}
		for _, path := range o.Paths(value) {
			if path != "" {
				out = append(out, Read{Path: path, Glob: true})
			}
		}
	}
	return out
}

// gocriticInfos are the checkers by name, the embedded ones included, which it
// loads.
var gocriticInfos = sync.OnceValues(func() (map[string]*gocriticlinter.CheckerInfo, error) {
	if err := gocritic.InitEmbeddedRules(); err != nil {
		return nil, err
	}
	m := map[string]*gocriticlinter.CheckerInfo{}
	for _, info := range gocriticlinter.GetCheckersInfo() {
		m[info.Name] = info
	}
	return m, nil
})

// gocriticOption declares a checker's parameter as an option.
func gocriticOption(name string, p *gocriticlinter.CheckerParam) Option {
	var o Option
	switch p.Value.(type) {
	case int:
		o = parsedOption(name, IntType, p.Value, &p.Value, func(v any) (any, error) { return intOpt(v) })
	case bool:
		o = parsedOption(name, BoolType, p.Value, &p.Value, func(v any) (any, error) { return boolOpt(v) })
	case string:
		o = parsedOption(name, StringType, p.Value, &p.Value, func(v any) (any, error) { return stringOpt(v) })
	default:
		panic(fmt.Sprintf("gocritic: parameter %s has unsupported type %T", name, p.Value))
	}
	o.anyCase = true          // as in golangci-lint
	o.Globs = name == "rules" // ruleguard's, the only parameter that names files
	return o
}

func gocriticAnalyzer(name, doc string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name,
		Doc:  doc,
		Run: func(pass *analysis.Pass) (any, error) {
			pass = onDisk(pass) // ruleguard takes the text of code from there
			infos, err := gocriticInfos()
			if err != nil {
				return nil, fmt.Errorf("gocritic: %w", err)
			}
			info := infos[name]
			if info == nil {
				return nil, fmt.Errorf("gocritic: checker %s is not registered", name)
			}
			ctx := gocriticlinter.NewContext(pass.Fset, gocriticSizes)
			ctx.SetGoVersion(passGoVersion(pass))
			c, err := gocriticlinter.NewChecker(ctx, info)
			if err != nil {
				return nil, err
			}
			typesInfo := pass.TypesInfo
			if name == "evalOrder" {
				typesInfo = withoutFuncFields(typesInfo)
			}
			ctx.SetPackageInfo(typesInfo, pass.Pkg)
			for _, f := range pass.Files {
				if name == "importShadow" {
					ctx.SetFileInfo(f.Name.Name, f)
				}
				for _, w := range c.Check(f) {
					pass.Report(analysis.Diagnostic{Pos: w.Pos, Message: w.Text})
				}
			}
			return nil, nil
		},
	}
}

// withoutFuncFields returns the information without the uses of struct fields
// that are functions. evalOrder takes a selector with a signature for a method,
// and panics on one without a receiver. Recovering instead would lose the other
// findings, so it gets no type for these fields, which are no methods.
func withoutFuncFields(info *types.Info) *types.Info {
	var fields []*ast.Ident
	for id, obj := range info.Uses {
		if v, ok := obj.(*types.Var); ok && v.IsField() {
			if _, ok := v.Type().(*types.Signature); ok {
				fields = append(fields, id)
			}
		}
	}
	if len(fields) == 0 {
		return info
	}
	out := *info
	out.Uses = maps.Clone(info.Uses) // other analyzers read the original
	for _, id := range fields {
		delete(out.Uses, id)
	}
	return &out
}
