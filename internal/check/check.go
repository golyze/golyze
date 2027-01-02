// Package check parses and type-checks a package graph from source, in
// parallel and in dependency order.
package check

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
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
	Pkg   *load.Package
	Mode  Mode
	Files []*ast.File
	// Texts has, of a ModeFull unit, the ID of the text that each of Files was parsed
	// from. The disk can have another one by now.
	Texts       map[string]report.TextID
	Types       *types.Package
	Info        *types.Info
	ParseErrors []error
	TypeErrors  []types.Error
	// GoErrors are what the go command refuses the package for and go/types
	// accepts. The types are complete all the same.
	GoErrors []types.Error
	// TestMain is where the files of a test declare the function that go test
	// allows once for a package and its external test package.
	TestMain token.Pos
	// DepErrors is set when an imported package failed to parse or check.
	DepErrors bool
	// DepTypeErrors is set when an imported package, also an indirect one,
	// has type errors.
	DepTypeErrors bool
	// Omitted are errors of go/types that are not in TypeErrors, because they can
	// be false: cgo failed on the package or on one that it needs, go could not
	// read its imports, or they are about a type that does not exist in another
	// package.
	Omitted []types.Error
	// Trimmed: function bodies were dropped after parsing. The soft errors of
	// go/types, which code without them has, are not recorded then: imports
	// that nothing uses, and an init or a generic function without a body.
	Trimmed bool
	// LostToCgo is set when cgo failed on the package, or on one that it needs,
	// and TypeErrors or MissingTypes say so.
	LostToCgo bool
	// DepCgoErrors is set when cgo failed on an imported package, also an
	// indirect one.
	DepCgoErrors bool
	// MissingTypes are uses of types that do not exist, the first in each
	// file, when the check reported no error because imported packages
	// declare them, or only errors that can be false (see Omitted). Parts of the
	// source have no type then.
	MissingTypes []types.Error
	// Refers lists the package-level objects of other packages that the
	// checked source names, and DotImports the paths the files import
	// with a dot, recorded in every mode: an importer's cache entry holds
	// while these keep their meaning.
	Refers     []types.Object
	DotImports []string
	// BrokenImports are the issues at imports that lead to a package with
	// syntax errors, to one that go cannot build, or to a type error that no target
	// reports.
	BrokenImports []ImportError
	// broken has what the imported packages pass on, by their ID.
	broken map[string]unreported
	// wrong has the type errors that they pass on, by their ID.
	wrong map[string]string
}

// Import records on u the errors of dep, a package it imports. It comes
// before the type check of u.
func (u *Unit) Import(dep *Unit) {
	if dep.Types == nil || len(dep.ParseErrors) > 0 || dep.DepErrors {
		u.DepErrors = true
	}
	if len(dep.TypeErrors) > 0 || dep.DepTypeErrors {
		u.DepTypeErrors = true
	}
	if len(dep.Pkg.Built().CgoErrors) > 0 || dep.DepCgoErrors {
		u.DepCgoErrors = true
	}
	if b := dep.unreported(); b.why != "" {
		if u.broken == nil {
			u.broken = map[string]unreported{}
		}
		u.broken[dep.Pkg.ID] = b
	}
	if why := dep.TypeErrorPassedOn(); why != "" {
		if u.wrong == nil {
			u.wrong = map[string]string{}
		}
		u.wrong[dep.Pkg.ID] = why
	}
}

// Untyped reports whether type information of the unit is missing or may be.
// Analyzers without RunDespiteErrors do not expect that.
func (u *Unit) Untyped() bool {
	return u.Types == nil || u.DepErrors || len(u.ParseErrors)+len(u.TypeErrors)+len(u.MissingTypes) > 0
}

// FakesC reports whether the check took everything from C as valid, since cgo did not run
// on the package. Expressions with it have no type, and no error says so.
func (u *Unit) FakesC() bool { return u.Pkg.Cgo && !u.Pkg.Built().Compiled }

// ForNewerGo reports whether an error only says that a file or package is for a later
// Go than the one that golyze was built with. go/types says it and checks on, so what
// it cannot read has an error of its own.
func ForNewerGo(e types.Error) bool { return strings.Contains(e.Msg, "requires newer Go version") }

// Options control one check.
type Options struct {
	Fset  *token.FileSet
	Sizes types.Sizes
	Mode  func(*load.Package) Mode
	Procs int
	// ReadFile reads source; nil reads from disk.
	ReadFile func(string) ([]byte, error)
	// GoRoot and Toolchain are of the Go installation that builds the code. Without
	// them, a //go:debug line with a setting that Go does not have is not reported.
	GoRoot, Toolchain string
	// Preparse, when set, holds files parsed for ModeFull units before
	// go list answered.
	Preparse *Preparse
	// Refers, when set, says which packages record Unit.Refers; nil means
	// all of them.
	Refers func(*load.Package) bool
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
				u.Import(ds.unit)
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
	files, texts, errs := parseFiles(o, u.Mode, u.Pkg)
	u.Files, u.Texts = files, texts
	u.ParseErrors = append(u.ParseErrors, errs...)
}

// blankedText has buffers for sources without function bodies.
var blankedText = sync.Pool{New: func() any { return new([]byte) }}

// ParseError is the syntax errors of one file. Their positions are where
// //line directives put them, which can be a file that golyze shows nothing of.
type ParseError struct {
	error
	// Written is where the first of them stands in the file as written.
	Written token.Position
	// InImports is set when they keep go from reading every import (see
	// inImports).
	InImports bool
}

func (e *ParseError) Unwrap() error { return e.error }

// parseFiles parses the files of a package. Linters compare positions in one
// file with those in another, so the positions always ascend in the order of
// Built.GoFiles.
func parseFiles(o Options, m Mode, p *load.Package) ([]*ast.File, map[string]report.TextID, []error) {
	mode := parser.SkipObjectResolution
	if m != ModeAPI {
		// Published analyzers such as ineffassign still read ast.Ident.Obj,
		// so analyzed packages keep object resolution.
		mode = parser.ParseComments
	}
	built := p.Built()
	files := make([]*ast.File, 0, len(built.GoFiles))
	texts := map[string]report.TextID{}
	var errs []error
	var made []cgoFile
	var last token.Pos
	// The text without bodies is read once, and syntax has copies of its parts.
	blanked := blankedText.Get().(*[]byte)
	defer blankedText.Put(blanked)
	add := func(f *ast.File, err error) {
		var list scanner.ErrorList
		if errors.As(err, &list) && len(list) > 0 && f != nil {
			tf := o.Fset.File(f.FileStart)
			err = &ParseError{err, tf.PositionFor(tf.Pos(list[0].Pos.Offset), false), inImports(tf, f, list)}
		}
		if err != nil {
			errs = append(errs, err)
		}
		if f != nil {
			files = append(files, f)
			last = f.FileStart
		}
	}
	for _, name := range built.GoFiles {
		if m == ModeFull && o.Preparse != nil {
			// A file parsed before the previous one of the unit was, as
			// when another unit took that one, would be out of order.
			if f, text, err, ok := o.Preparse.take(name); ok && f != nil && f.FileStart > last {
				texts[name] = text
				add(f, err)
				continue
			}
		}
		src, err := o.ReadFile(name)
		if err != nil {
			add(nil, err)
			continue
		}
		if m != ModeFull {
			if out := blankBodies(src, *blanked); len(out) > 0 && &out[0] != &src[0] {
				src, *blanked = out, out
			}
		} else {
			texts[name] = report.IDOf(src)
		}
		f, err := parser.ParseFile(o.Fset, name, src, mode)
		if f != nil && built.Compiled && !slices.Contains(p.Sources, name) {
			made = append(made, cgoFile{o.Fset.File(f.FileStart), src})
			if m != ModeFull {
				*blanked = nil // made keeps it
			}
		}
		add(f, err)
	}
	if len(made) > 0 {
		sourceNames(o.Fset, made, p)
	}
	return files, texts, errs
}

func typecheck(o Options, u *Unit, lookup func(id string) *types.Package) {
	p := u.Pkg
	// Without a type that does not exist, no size can be wrong.
	built := p.Built()
	lost := len(built.CgoErrors) > 0 || u.DepCgoErrors || u.DepTypeErrors || u.DepErrors
	sized := importsUnsafe(u.Files)
	conf := types.Config{
		GoVersion: p.GoVersion(),
		Sizes:     o.Sizes,
		// A package that does not use cgo and imports "C" is one whose tests
		// do, which go does not build.
		FakeImportC:      (p.Standard || p.Cgo) && !built.Compiled,
		IgnoreFuncBodies: u.Mode != ModeFull,
		Error: func(err error) {
			if te, ok := err.(types.Error); ok && (!u.Trimmed || !te.Soft) {
				u.TypeErrors = append(u.TypeErrors, te)
			}
		},
		Importer: importerFunc(func(path string) (*types.Package, error) {
			if path == "unsafe" {
				return types.Unsafe, nil
			}
			if path == "C" {
				return nil, errors.New("go does not support cgo in tests")
			}
			if why := p.Stated(path).Refused; why != "" {
				return nil, errors.New(why)
			}
			id, ok := importedID(p, path)
			// Nothing waited for a package that go did not list as an import, so
			// whether the lookup finds it differs between runs. go does not list
			// what the files that cgo makes import.
			if ok || built.Compiled {
				if tp := lookup(id); tp != nil {
					return tp, nil
				}
			}
			return nil, &importError{path: path}
		}),
	}
	if u.Mode == ModeAPI {
		for _, f := range u.Files {
			elideVarElements(f)
		}
	}
	check := func(record bool) (*types.Package, *types.Info) {
		u.TypeErrors = nil
		info := &types.Info{
			Types: map[ast.Expr]types.TypeAndValue{},
			Uses:  map[*ast.Ident]types.Object{},
		}
		if u.Mode != ModeAPI {
			info.Defs = map[*ast.Ident]types.Object{}
			info.Implicits = map[ast.Node]types.Object{}
			info.Selections = map[*ast.SelectorExpr]*types.Selection{}
			info.Scopes = map[ast.Node]*types.Scope{}
			info.Instances = map[*ast.Ident]types.Instance{}
			info.FileVersions = map[*ast.File]string{}
			u.Info = info
		} else if !record {
			info = nil
		}
		// Without a name, go/types takes the first file's, so external test
		// files that agree with each other could name any package.
		name := ""
		if p.IsExternalTest() {
			name = p.Name
		}
		pkg := types.NewPackage(p.PkgPath, name)
		// The error it returns is the first of those that conf.Error gets.
		_ = types.NewChecker(&conf, o.Fset, pkg, info).Files(u.Files)
		return pkg, info
	}
	var info *types.Info
	u.Types, info = check(lost && sized)
	var first []types.Error
	noSize := false
	if sized && (lost || len(u.TypeErrors) > 0) {
		if info == nil {
			u.Types, info = check(true)
		}
		first = u.TypeErrors
		noSize = u.checkSizes(info, check)
	}
	pkg, info := u.Types, u.Info
	unread := u.omitForUnlistedImports(o.Fset) || u.omitForUnreadImports(o.Fset)
	// A syntax error says itself why a package is not analyzed, so there only
	// type errors need missingTypes: they can come from what cgo failed on. A
	// size without a value counts as one, since errors about it are left out.
	unparsed, wrong := u.DepErrors || len(u.ParseErrors) > 0, len(u.TypeErrors) > 0 || noSize
	if len(built.CgoErrors) > 0 {
		// Those of go/types are left out, except about imports. A constant from
		// C has no value here, so valid code has errors, such as duplicate keys
		// of a map.
		if !unread {
			u.omitAllButImports()
		}
		if len(u.ParseErrors) == 0 {
			u.TypeErrors = append(u.TypeErrors, cgoErrors(o.Fset, u)...)
			u.LostToCgo = true
		}
	} else if info != nil && !unread && lost && (wrong || !unparsed) {
		u.MissingTypes = missingTypes(o.Fset, u)
		switch {
		case len(u.MissingTypes) == 0:
		case !u.LostToCgo:
			u.omitFollowOns()
		case p.InCycle() || u.DepErrors: // an import cycle stays one whatever cgo does
			u.omitAllButImports()
		default:
			u.Omitted, u.TypeErrors = u.TypeErrors, nil
		}
	}
	if noSize && len(u.ParseErrors)+len(u.TypeErrors)+len(u.MissingTypes)+len(u.Omitted) == 0 {
		// A size can be the error itself, as in type A [unsafe.Sizeof(A{})]int.
		u.TypeErrors = first
	}
	u.addGoReasons(o.Fset)
	u.addStrayTest(o)
	u.addCompilerReasons(o)
	u.placeCgoErrors(o.Fset)
	u.addBrokenImports(o.Fset)
	if pkg != nil && (o.Refers == nil || o.Refers(p)) {
		u.Refers, u.DotImports = referred(pkg, info, u.Files)
	}
	if u.Mode == ModeAPI {
		dropLocals(pkg)
	}
	if u.Mode == ModeDecl {
		for _, f := range u.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok {
					fd.Body = nil
				}
				emptyFuncLits(d)
			}
		}
	}
}

// emptyFuncLits removes the statements of function literals, such as in the value of a
// package variable. Syntax needs a body in each.
func emptyFuncLits(d ast.Decl) {
	ast.Inspect(d, func(n ast.Node) bool {
		lit, ok := n.(*ast.FuncLit)
		if ok {
			lit.Body = &ast.BlockStmt{Lbrace: lit.Body.Lbrace, Rbrace: lit.Body.Rbrace}
		}
		return !ok
	})
}

// importsUnsafe reports whether one of the files imports unsafe.
func importsUnsafe(files []*ast.File) bool {
	return slices.ContainsFunc(files, func(f *ast.File) bool {
		return slices.ContainsFunc(f.Imports, func(spec *ast.ImportSpec) bool { return spec.Path.Value == `"unsafe"` || spec.Path.Value == "`unsafe`" })
	})
}

// omitAllButImports moves the type errors that are not about an import to
// u.Omitted.
func (u *Unit) omitAllButImports() {
	all := u.TypeErrors
	u.TypeErrors = nil
	for _, e := range all {
		if strings.HasPrefix(e.Msg, "could not import ") {
			u.TypeErrors = append(u.TypeErrors, e)
		} else {
			u.Omitted = append(u.Omitted, e)
		}
	}
}

// referred lists the package-level objects of other packages that the
// checked source names, and the paths files import with a dot. A field
// or method is left out: its value or type comes from such an object,
// whose type names it. With info, the objects are those info.Uses
// resolves identifiers to. Without it (ModeAPI, whose check records none,
// as a map of every identifier cost more than the check), they are those
// that pkg.Name selectors name; a local that shadows an import adds an
// object at most, and a dot import is answered by dot.
func referred(pkg *types.Package, info *types.Info, files []*ast.File) (objs []types.Object, dot []string) {
	seen := map[types.Object]bool{}
	add := func(obj types.Object) {
		op := obj.Pkg()
		if op == nil || op == pkg || obj.Parent() != op.Scope() || seen[obj] {
			return
		}
		seen[obj] = true
		objs = append(objs, obj)
	}
	if info != nil {
		for _, obj := range info.Uses {
			add(obj)
		}
	} else {
		byPath := map[string]*types.Package{}
		for _, ip := range pkg.Imports() {
			byPath[ip.Path()] = ip
		}
		for _, f := range files {
			names := map[string]*types.Package{}
			for _, spec := range f.Imports {
				path, err := strconv.Unquote(spec.Path.Value)
				ip := byPath[path]
				if err != nil || ip == nil {
					continue
				}
				name := ip.Name()
				if spec.Name != nil {
					name = spec.Name.Name
				}
				names[name] = ip
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if x, ok := sel.X.(*ast.Ident); ok {
						if ip := names[x.Name]; ip != nil {
							if obj := ip.Scope().Lookup(sel.Sel.Name); obj != nil {
								add(obj)
							}
						}
					}
				}
				return true
			})
		}
	}
	for _, f := range files {
		for _, spec := range f.Imports {
			if spec.Name != nil && spec.Name.Name == "." {
				if path, err := strconv.Unquote(spec.Path.Value); err == nil && !slices.Contains(dot, path) {
					dot = append(dot, path)
				}
			}
		}
	}
	return objs, dot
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
