package load

import (
	"bytes"
	"go/ast"
	gobuild "go/build"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Missing is a name that a package of a build does not declare.
type Missing struct {
	Dir     string
	Package string // the name of the package
	Type    string // whose method it would be, or ""
	Name    string
	// Tests: a declaration in a test file counts too.
	Tests bool
}

// Outside is a Go file that declares a Missing name and that the constraints of
// the build leave out.
type Outside struct {
	File string
	// More is the number of other such files.
	More int
	// ByName: the name of the file leaves it out, such as x_linux.go.
	ByName bool
	// Constraint has the lines that leave it out, or "".
	Constraint string
	// Tags are all tags of a build that has the file and differs from this one
	// only in having more of them. It is empty when there is none, and for the
	// tag ignore, which no build is meant to have.
	Tags []string
	// rank is lower for a file that is likelier to be the one meant.
	rank int
}

// FindOutside returns, for each name, the file outside the build that declares it,
// if there is one: of several, one that tags bring in, or else one for Linux, which
// is what the servers and the CI of the code mostly run. tags are those of the
// configuration. It reads the directories of the names, so it is for a run that
// found names missing.
func FindOutside(tags []string, missing []Missing) map[Missing]Outside {
	byDir := map[string][]Missing{}
	for _, m := range missing {
		if !slices.Contains(byDir[m.Dir], m) {
			byDir[m.Dir] = append(byDir[m.Dir], m)
		}
	}
	var ctxt *gobuild.Context
	out := map[Missing]Outside{}
	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			// go takes the others in no build.
			if name := e.Name(); !strings.HasSuffix(name, ".go") || name[0] == '_' || name[0] == '.' {
				continue
			}
			path := filepath.Join(dir, e.Name())
			declared, src, f := declaredIn(path, byDir[dir])
			if len(declared) == 0 {
				continue
			}
			if ctxt == nil {
				c := fileContext(ReadGoEnv(Options{}), tags)
				ctxt = &c
			}
			o, ok := outside(*ctxt, path, src, f)
			if !ok {
				continue
			}
			for _, m := range declared {
				first, found := out[m]
				if found && first.rank <= o.rank {
					first.More++
					out[m] = first
					continue
				}
				better := o
				if found {
					better.More = first.More + 1
				}
				out[m] = better
			}
		}
	}
	return out
}

// declaredIn returns those of the names that a file declares, with its text and
// syntax.
func declaredIn(path string, names []Missing) ([]Missing, []byte, *ast.File) {
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return nil, nil, nil
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, nil
	}
	named := func(m Missing) bool {
		return (m.Tests || !strings.HasSuffix(path, "_test.go")) && bytes.Contains(src, []byte(m.Name))
	}
	// golang.org/x/sys/unix has hundreds of large files, few of which have the name.
	if !slices.ContainsFunc(names, named) {
		return nil, nil, nil
	}
	f, _ := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil || f.Name == nil {
		return nil, nil, nil
	}
	type declaration struct{ of, name string }
	declares := map[declaration]bool{}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			of := ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				if of = receiver(d.Recv.List[0].Type); of == "" {
					continue
				}
			}
			declares[declaration{of, d.Name.Name}] = true
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					declares[declaration{"", s.Name.Name}] = true
				case *ast.ValueSpec:
					for _, n := range s.Names {
						declares[declaration{"", n.Name}] = true
					}
				}
			}
		}
	}
	var out []Missing
	for _, m := range names {
		if named(m) && m.Package == f.Name.Name && declares[declaration{m.Type, m.Name}] {
			out = append(out, m)
		}
	}
	return out, src, f
}

// receiver returns the name of the type of a receiver, or "".
func receiver(x ast.Expr) string {
	for {
		switch t := x.(type) {
		case *ast.ParenExpr:
			x = t.X
		case *ast.StarExpr:
			x = t.X
		case *ast.IndexExpr:
			x = t.X
		case *ast.IndexListExpr:
			x = t.X
		case *ast.Ident:
			return t.Name
		default:
			return ""
		}
	}
}

// outside says why ctxt leaves out a file, and reports whether it does.
func outside(ctxt gobuild.Context, path string, src []byte, f *ast.File) (Outside, bool) {
	name := filepath.Base(path)
	if builds(ctxt, name, src) {
		return Outside{}, false
	}
	o := Outside{File: path, ByName: !builds(ctxt, name, noConstraint), rank: mostTags + 2}
	linux := ctxt
	linux.GOOS = "linux"
	if builds(linux, name, src) {
		o.rank = mostTags + 1
	}
	if builds(ctxt, "x.go", src) {
		return o, true
	}
	o.Constraint = strings.Join(constraintLines(f), " and ")
	if tags := tagsFor(ctxt, name, src, f); len(tags) > 0 {
		o.Tags, o.rank = tags, len(tags)-len(ctxt.BuildTags)
	}
	return o, true
}

// GoFlagsTags returns the build tags of GOFLAGS, of the environment or of
// go env -w.
func GoFlagsTags() []string { return buildTags(nil, goFlags()) }
