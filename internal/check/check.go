// Package check parses and type-checks a package graph from source, in
// parallel and in dependency order.
package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"runtime"
	"sync"

	"github.com/wadackel/golyze/internal/load"
)

// Mode says how much of a package to check.
type Mode int

const (
	// ModeAPI checks declarations only: enough for importers.
	ModeAPI Mode = iota
	// ModeFull checks function bodies, records types.Info and keeps
	// comments, as analyzers need.
	ModeFull
	// ModeDecl checks declarations as ModeAPI does but records types.Info
	// and keeps comments, for analyzers whose facts come from declarations.
	// Function bodies are removed after checking, so no analyzer walks
	// syntax that has no type information.
	ModeDecl
)

// Unit is one checked package.
type Unit struct {
	Pkg         *load.Package
	Mode        Mode
	Files       []*ast.File
	Types       *types.Package
	Info        *types.Info
	ParseErrors []error
	TypeErrors  []types.Error
	// DepErrors is set when an imported package failed to parse or check.
	DepErrors bool
}

// Options control one check.
type Options struct {
	Fset  *token.FileSet
	Sizes types.Sizes
	Mode  func(*load.Package) Mode
	Procs int
	// ReadFile reads source; nil reads from disk.
	ReadFile func(string) ([]byte, error)
	// Preparse, when set, holds files parsed for ModeFull units before
	// go list answered.
	Preparse *Preparse
}

// Check parses and type-checks every package of g that some root
// depends on.
func Check(g *load.Graph, o Options) map[*load.Package]*Unit {
	procs := o.Procs
	if procs <= 0 {
		procs = runtime.GOMAXPROCS(0)
	}
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	sem := make(chan struct{}, procs)
	type state struct {
		unit *Unit
		done chan struct{}
	}
	states := make(map[*load.Package]*state, len(g.Packages))
	for _, p := range g.Packages {
		if p.IsTestMain() {
			continue
		}
		states[p] = &state{unit: &Unit{Pkg: p, Mode: o.Mode(p)}, done: make(chan struct{})}
	}
	var wg sync.WaitGroup
	for p, st := range states {
		wg.Go(func() {
			defer close(st.done)
			u := st.unit
			sem <- struct{}{}
			parseUnit(o, u)
			<-sem
			for _, dep := range p.Imports {
				ds := states[dep]
				if ds == nil {
					continue
				}
				<-ds.done
				if ds.unit.Types == nil || len(ds.unit.ParseErrors) > 0 || ds.unit.DepErrors {
					u.DepErrors = true
				}
			}
			sem <- struct{}{}
			typecheck(o, u, func(id string) *types.Package {
				if ds := states[g.ByID[id]]; ds != nil {
					return ds.unit.Types
				}
				return nil
			})
			<-sem
		})
	}
	wg.Wait()
	out := make(map[*load.Package]*Unit, len(states))
	for p, st := range states {
		out[p] = st.unit
	}
	return out
}

// Parse reads and parses the unit's files.
func Parse(o Options, u *Unit) {
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	parseUnit(o, u)
}

// TypeCheck checks a parsed unit; lookup returns the checked package for an
// import's ID.
func TypeCheck(o Options, u *Unit, lookup func(id string) *types.Package) {
	typecheck(o, u, lookup)
}

func parseUnit(o Options, u *Unit) {
	files, errs := parseFiles(o, u.Mode, u.Pkg.GoFiles)
	u.Files = files
	u.ParseErrors = append(u.ParseErrors, errs...)
}

func parseFiles(o Options, m Mode, names []string) ([]*ast.File, []error) {
	mode := parser.SkipObjectResolution
	if m != ModeAPI {
		// ineffassign still reads ast.Ident.Obj, so analyzed packages keep
		// object resolution.
		mode = parser.ParseComments
	}
	files := make([]*ast.File, 0, len(names))
	var errs []error
	for _, name := range names {
		if m == ModeFull && o.Preparse != nil {
			if f, err, ok := o.Preparse.take(name); ok {
				if err != nil {
					errs = append(errs, err)
				}
				if f != nil {
					files = append(files, f)
				}
				continue
			}
		}
		src, err := o.ReadFile(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if m != ModeFull {
			src = blankBodies(src)
		}
		f, err := parser.ParseFile(o.Fset, name, src, mode)
		if err != nil {
			errs = append(errs, err)
		}
		if f != nil {
			files = append(files, f)
		}
	}
	return files, errs
}

func typecheck(o Options, u *Unit, lookup func(id string) *types.Package) {
	p := u.Pkg
	conf := types.Config{
		GoVersion:        p.GoVersion(),
		Sizes:            o.Sizes,
		FakeImportC:      !p.Compiled,
		IgnoreFuncBodies: u.Mode != ModeFull,
		Error: func(err error) {
			if te, ok := err.(types.Error); ok {
				u.TypeErrors = append(u.TypeErrors, te)
			}
		},
		Importer: importerFunc(func(path string) (*types.Package, error) {
			if path == "unsafe" {
				return types.Unsafe, nil
			}
			id, ok := p.ImportMap[path]
			if !ok {
				id = path
			}
			if tp := lookup(id); tp != nil {
				return tp, nil
			}
			return nil, &importError{path: path}
		}),
	}
	if u.Mode != ModeAPI {
		u.Info = &types.Info{
			Types:        map[ast.Expr]types.TypeAndValue{},
			Defs:         map[*ast.Ident]types.Object{},
			Uses:         map[*ast.Ident]types.Object{},
			Implicits:    map[ast.Node]types.Object{},
			Selections:   map[*ast.SelectorExpr]*types.Selection{},
			Scopes:       map[ast.Node]*types.Scope{},
			Instances:    map[*ast.Ident]types.Instance{},
			FileVersions: map[*ast.File]string{},
		}
	}
	if u.Mode == ModeAPI {
		for _, f := range u.Files {
			elideVarElements(f)
		}
	}
	pkg, _ := conf.Check(p.PkgPath, o.Fset, u.Files, u.Info)
	u.Types = pkg
	if u.Mode == ModeDecl {
		for _, f := range u.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok {
					fd.Body = nil
				}
			}
		}
	}
}

type importerFunc func(path string) (*types.Package, error)

func (f importerFunc) Import(path string) (*types.Package, error) { return f(path) }

type importError struct{ path string }

func (e *importError) Error() string { return "could not import " + e.path }

// elideVarElements drops the elements of the composite literals that
// initialize package-level variables, for a package checked for its API
// alone: such a literal's type is the type it names, whatever its
// elements. An array of `[...]` length is kept, as its elements set its
// length. Tables (Unicode data, protobuf descriptors) made most of the
// check time of some dependencies.
func elideVarElements(f *ast.File) {
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			for _, v := range s.(*ast.ValueSpec).Values {
				elideElements(v)
			}
		}
	}
}

func elideElements(e ast.Expr) {
	switch e := e.(type) {
	case *ast.ParenExpr:
		elideElements(e.X)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			elideElements(e.X)
		}
	case *ast.CompositeLit:
		if e.Type == nil {
			return
		}
		if at, ok := e.Type.(*ast.ArrayType); ok {
			if _, ok := at.Len.(*ast.Ellipsis); ok {
				return
			}
		}
		e.Elts = nil
	}
}
