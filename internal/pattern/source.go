package pattern

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/imports"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// Source is one type-checked file, for looking at what rules see in it.
type Source struct {
	t    *Tester
	file *ast.File
	pkg  *types.Package
	info *types.Info
	// position gives a position in the file as its author has it.
	position func(token.Pos) token.Position
	// added is the number of declarations of file that are imports the
	// author did not write, which come first.
	added int
	// text is what the parser read of the file. canFix: the file is the
	// author's, and not what cgo made of it.
	text   []byte
	canFix bool
}

// Report returns the findings of the rule in the file.
func (s *Source) Report(r *Rule, opts map[string]any) []Finding {
	read := func(string) ([]byte, error) {
		if !s.canFix {
			return nil, errors.New("golyze fixes no file that imports \"C\"")
		}
		return s.text, nil
	}
	found := s.t.report(r, s.file, s.pkg, s.info, opts, read, unknown)
	for i := range found {
		found[i].Pos = s.position(found[i].pos)
	}
	// An import or a package clause that golyze added is nowhere in the
	// author's file. The clause of a snippet stands on a line above it.
	found = slices.DeleteFunc(found, func(f Finding) bool {
		added := s.added > 0 && f.pos >= s.file.Decls[0].Pos() && f.pos < s.file.Decls[s.added-1].End()
		return added || f.Pos.Line < 1
	})
	return shown(result{text: string(s.text), findings: found})
}

// Package checks the file name together with its package, as golyze run
// does, so that its names are those that run matches. An error says why the
// file cannot be checked as part of a package. cgoDir keeps cgo's output;
// without one it goes to a directory that all users of the machine share.
func (t *Tester) Package(name string, tags []string, cgoDir string) (*Source, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	want, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	// go list reads no further than the imports, so it takes a file with a
	// syntax error below them.
	if _, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution); err != nil {
		return nil, err
	}
	// From the file's own directory, so that a file of a nested module
	// loads in that module.
	l := fileLoad{t: t, want: want, o: load.Options{Dir: filepath.Dir(name), Patterns: []string{"."}, Tests: strings.HasSuffix(name, "_test.go"), Tags: tags, CgoDir: cgoDir}}
	if err := l.check(nil); err != nil {
		return nil, err
	}
	// Like the examples, the file may name standard library packages without
	// importing them. A file that imports "C" does not build without them,
	// and cgo's output stands in its place; an import added to the standard
	// library itself could make a cycle.
	var add []string
	if !l.unit.Pkg.Standard && slices.ContainsFunc(l.unit.Pkg.GoFiles, l.isWanted) {
		add = t.missingImports(l.unit, l.file)
	}
	if len(add) > 0 {
		for _, p := range add {
			if l.graph.ByID[p] == nil {
				l.o.Patterns = append(l.o.Patterns, p)
			}
		}
		if err := l.check(add); err != nil {
			return nil, err
		}
	}
	// Positions follow line directives only in cgo's output, which points
	// back at its source with them: a file that go reads is the author's own.
	compiled := l.unit.Pkg.Compiled && !slices.Contains(l.unit.Pkg.Sources, t.fset.PositionFor(l.file.Package, false).Filename)
	specs := quoted(add)
	src := &Source{t: t, file: l.file, pkg: l.unit.Types, info: l.unit.Info, added: len(specs), position: t.written(l.file, specs, compiled)}
	// The file that cgo makes of one has another name.
	if name := t.fset.File(l.file.Package).Name(); l.isWanted(name) {
		if src.text, err = l.read(name, add); err != nil {
			return nil, err
		}
		src.canFix = true
	}
	return src, nil
}

// written gives positions of f as its author wrote it, without the imports
// of specs on the line of its package clause. adjusted follows line
// directives, which the files cgo generates point back at their source with.
func (t *Tester) written(f *ast.File, specs []string, adjusted bool) func(token.Pos) token.Position {
	width := 0
	for _, s := range specs {
		width += len(importText(s))
	}
	name := t.fset.PositionFor(f.Name.End(), adjusted)
	return func(pos token.Pos) token.Position {
		p := t.fset.PositionFor(pos, adjusted)
		if p.Line == name.Line && p.Column > name.Column {
			p.Column -= width
		}
		return p
	}
}

func quoted(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = strconv.Quote(p)
	}
	return out
}

func importText(spec string) string { return ";import " + spec }

type fileLoad struct {
	t     *Tester
	o     load.Options
	want  fs.FileInfo
	graph *load.Graph
	unit  *check.Unit
	file  *ast.File
}

// read returns the text of a file, the wanted one with the imports of add.
func (l *fileLoad) read(name string, add []string) ([]byte, error) {
	b, err := os.ReadFile(name)
	if err != nil || len(add) == 0 || !l.isWanted(name) {
		return b, err
	}
	return withImports(b, quoted(add)), nil
}

var errNotBuilt = errors.New("go does not build it as part of a package")

func (l *fileLoad) isWanted(name string) bool {
	fi, err := os.Stat(name)
	return err == nil && os.SameFile(fi, l.want)
}

// check loads and type-checks the package of the wanted file, with the
// packages of add imported into it.
func (l *fileLoad) check(add []string) error {
	g, err := load.Load(l.o)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(g.Roots, func(p *load.Package) bool { return slices.ContainsFunc(p.Sources, l.isWanted) })
	if i < 0 {
		return errNotBuilt
	}
	p := g.Roots[i]
	// The type check of a package waits only for what it imports.
	for _, path := range add {
		if dep := g.ByID[path]; dep != nil && !slices.Contains(p.Imports, dep) {
			p.Imports = append(p.Imports, dep)
		}
	}
	arch := g.GoEnv["GOARCH"]
	if arch == "" {
		arch = runtime.GOARCH
	}
	units := check.Check(g, check.Options{
		Fset:  l.t.fset,
		Sizes: types.SizesFor("gc", arch),
		Mode: func(q *load.Package) check.Mode {
			if q == p {
				return check.ModeFull
			}
			return check.ModeAPI
		},
		ReadFile: func(name string) ([]byte, error) { return l.read(name, add) },
	})
	u := units[p]
	for _, f := range u.Files {
		if l.isWanted(l.t.fset.PositionFor(f.Package, p.Compiled).Filename) {
			l.graph, l.unit, l.file = g, u, f
			return nil
		}
	}
	return errNotBuilt
}

// missingImports lists the standard library packages that f names without
// importing them, going by what the type check found undefined.
func (t *Tester) missingImports(u *check.Unit, f *ast.File) []string {
	undefined := map[token.Pos]bool{}
	for _, e := range slices.Concat(u.TypeErrors, u.Omitted) {
		if strings.HasPrefix(e.Msg, "undefined: ") {
			undefined[e.Pos] = true
		}
	}
	names := map[string]map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if x, ok := sel.X.(*ast.Ident); ok && undefined[x.Pos()] {
				if names[x.Name] == nil {
					names[x.Name] = map[string]bool{}
				}
				names[x.Name][sel.Sel.Name] = true
			}
		}
		return true
	})
	var out []string
	for name, sels := range names {
		if p := t.stdPackage(name, sels); p != "" {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// withImports adds import specs on the line of the package clause, so that
// no line of src moves. Source without one is returned as it is.
func withImports(src []byte, specs []string) []byte {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.PackageClauseOnly)
	if err != nil {
		return src
	}
	var add strings.Builder
	for _, s := range specs {
		add.WriteString(importText(s))
	}
	return slices.Insert(slices.Clone(src), fset.Position(f.Name.End()).Offset, []byte(add.String())...)
}

// Snippet checks source text alone, as the examples of a rule are: it may
// leave out the package clause and imports.
func (t *Tester) Snippet(src string) (*Source, error) {
	header := 0
	if !HasPackageClause(src) {
		src, header = "package p\n"+src, 1
	}
	specs := addedImports(src)
	if len(specs) > 0 {
		src = string(withImports([]byte(src), specs))
	}
	f, err := t.parse(src)
	if err != nil {
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 {
			return nil, fmt.Errorf("%d:%d: %s", list[0].Pos.Line-header, list[0].Pos.Column, list[0].Msg)
		}
		return nil, err
	}
	t.refused = nil
	pkg, info, _ := t.typeCheck(f)
	if t.refused != nil {
		return nil, t.refused
	}
	written := t.written(f, specs, false)
	return &Source{t: t, file: f, pkg: pkg, info: info, added: len(specs), text: []byte(src), canFix: true, position: func(pos token.Pos) token.Position {
		p := written(pos)
		p.Line -= header
		return p
	}}, nil
}

// addedImports returns the import specs that goimports adds to src, which
// may name packages of the repository. Its output is not used: it moves the
// lines of src.
func addedImports(src string) []string {
	fixed, err := imports.Process("example.go", []byte(src), nil)
	if err != nil {
		return nil
	}
	specs := func(b []byte) []string {
		f, err := parser.ParseFile(token.NewFileSet(), "", b, parser.ImportsOnly)
		if err != nil {
			return nil
		}
		var out []string
		for _, s := range f.Imports {
			spec := s.Path.Value
			if s.Name != nil {
				spec = s.Name.Name + " " + spec
			}
			out = append(out, spec)
		}
		return out
	}
	have := specs([]byte(src))
	return slices.DeleteFunc(specs(fixed), func(s string) bool { return slices.Contains(have, s) })
}
