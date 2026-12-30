package check

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strconv"
	"unsafe"

	"github.com/golyze/golyze/internal/load"
)

// Source has what the type check of single functions of one file needs, after the
// package was checked without its function bodies.
type Source struct {
	src     []byte
	base    int // of the file in the file set that the package was checked with
	imports []*ast.ImportSpec
}

// NewSource reads the file that holds pos.
func NewSource(tf *token.File, src []byte) (*Source, error) {
	if tf == nil || tf.Size() != len(src) {
		return nil, errors.New("another text than the one that was checked")
	}
	f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	return &Source{src: src, base: tf.Base(), imports: f.Imports}, nil
}

// Function is one function, checked apart from its package.
type Function struct {
	// File holds Decl alone.
	File *ast.File
	Decl *ast.FuncDecl
	Info *types.Info
}

// Imports has the import declarations of the file.
func (s *Source) Imports() []*ast.ImportSpec { return s.imports }

// CheckFunction type-checks the body of fn, which fd from s.Parse declares. The
// rest of the package is what its check without bodies made, so the objects that the
// body refers to are those that importers of the package see. dep returns the package
// that an import path of p stands for, with its types.
func CheckFunction(fset *token.FileSet, p *load.Package, s *Source, fn *types.Func, fd *ast.FuncDecl, dep func(path string) *types.Package) (*Function, error) {
	if scopeFields == nil {
		return nil, errors.New("go/types has other scopes")
	}
	sig := fn.Signature()
	info := &types.Info{
		Types:        map[ast.Expr]types.TypeAndValue{},
		Defs:         map[*ast.Ident]types.Object{fd.Name: fn},
		Uses:         map[*ast.Ident]types.Object{},
		Implicits:    map[ast.Node]types.Object{},
		Selections:   map[*ast.SelectorExpr]*types.Selection{},
		Scopes:       map[ast.Node]*types.Scope{},
		Instances:    map[*ast.Ident]types.Instance{},
		FileVersions: map[*ast.File]string{},
	}

	// The body is checked as that of a function literal in a function that declares the
	// parameters. go/types has no way to check it as what it is.
	pkg := fn.Pkg()
	outside, err := s.outside(p, pkg, fd, dep) // which can check pkg's imports: not under the lock
	if err != nil {
		return nil, err
	}
	mu := scopeLock(pkg)
	mu.Lock()
	defer mu.Unlock()
	children := (*[]*types.Scope)(unsafe.Add(unsafe.Pointer(pkg.Scope()), scopeFields[0]))
	was := *children
	*children = nil
	defer func() { *children = was }()
	start, end := fd.Pos(), fd.End()
	file := types.NewScope(pkg.Scope(), start, end, "file")
	outer := types.NewScope(file, start, end, "function")
	for tp := range sig.TypeParams().TypeParams() {
		outer.Insert(tp.Obj())
	}
	for tp := range sig.RecvTypeParams().TypeParams() {
		outer.Insert(tp.Obj())
	}
	if fd.Recv != nil && !define(info, outer, fd.Recv, sig.Recv()) {
		return nil, errors.New("another receiver")
	}
	params := make([]*types.Var, 0, sig.Params().Len())
	for v := range sig.Params().Variables() {
		params = append(params, v)
	}
	if !define(info, outer, fd.Type.Params, params...) {
		return nil, errors.New("other parameters")
	}
	for _, obj := range outside {
		file.Insert(obj)
	}

	// Without the names, so that the body refers to those above. The types are there for
	// info to have them.
	unnamed := &ast.FieldList{Opening: fd.Type.Params.Opening, Closing: fd.Type.Params.Closing}
	for _, l := range []*ast.FieldList{fd.Recv, fd.Type.Params} {
		if l != nil {
			for _, f := range l.List {
				unnamed.List = append(unnamed.List, &ast.Field{Type: f.Type})
			}
		}
	}
	if fd.Type.TypeParams != nil {
		i := 0
		for _, f := range fd.Type.TypeParams.List {
			for _, id := range f.Names {
				if i >= sig.TypeParams().Len() {
					return nil, errors.New("other type parameters")
				}
				info.Defs[id] = sig.TypeParams().At(i).Obj()
				i++
			}
		}
		all := &ast.FieldList{Opening: fd.Type.TypeParams.Opening, Closing: fd.Type.TypeParams.Closing}
		for _, f := range fd.Type.TypeParams.List {
			all.List = append(all.List, &ast.Field{Type: f.Type})
		}
		constraints := &ast.InterfaceType{Interface: all.Opening, Methods: all}
		if err := types.CheckExpr(fset, pkg, fd.Body.Lbrace, constraints, info); err != nil {
			return nil, err
		}
		delete(info.Types, constraints)
	}
	lit := &ast.FuncLit{Type: &ast.FuncType{Func: fd.Type.Func, Params: unnamed, Results: fd.Type.Results}, Body: fd.Body}
	if err := types.CheckExpr(fset, pkg, fd.Body.Lbrace, lit, info); err != nil {
		return nil, err
	}
	delete(info.Types, lit)
	f := &ast.File{Package: start, Name: ast.NewIdent(pkg.Name()), Decls: []ast.Decl{fd}, FileStart: start, FileEnd: end}
	info.FileVersions[f] = p.GoVersion()
	return &Function{f, fd, info}, nil
}

// define gives the names of fields the objects vars, and declares them in scope.
func define(info *types.Info, scope *types.Scope, fields *ast.FieldList, vars ...*types.Var) bool {
	i := 0
	for _, f := range fields.List {
		if len(f.Names) == 0 {
			i++
		}
		for _, id := range f.Names {
			if i >= len(vars) || vars[i].Name() != id.Name {
				return false
			}
			info.Defs[id] = vars[i]
			if id.Name != "_" {
				scope.Insert(vars[i])
			}
			i++
		}
	}
	return i == len(vars)
}

// outside lists what the names in fd can refer to in other packages.
func (s *Source) outside(p *load.Package, pkg *types.Package, fd *ast.FuncDecl, dep func(string) *types.Package) (objs []types.Object, err error) {
	names := map[string][]*ast.ImportSpec{}
	var dots []*types.Package
	resolve := func(spec *ast.ImportSpec) *types.Package {
		path, uerr := strconv.Unquote(spec.Path.Value)
		if uerr != nil {
			err = uerr
			return nil
		}
		if path == "unsafe" {
			return types.Unsafe
		}
		d := dep(path)
		if d == nil && err == nil {
			err = fmt.Errorf("no types of %s", path)
		}
		return d
	}
	for _, spec := range s.imports {
		switch {
		case spec.Name == nil:
			path, uerr := strconv.Unquote(spec.Path.Value)
			if uerr != nil {
				return nil, uerr
			}
			name := p.Stated(path).Name
			if path == "unsafe" {
				name = path
			}
			names[name] = append(names[name], spec)
		case spec.Name.Name == ".":
			dots = append(dots, resolve(spec))
		case spec.Name.Name != "_":
			names[spec.Name.Name] = append(names[spec.Name.Name], spec)
		}
	}
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	ast.Inspect(fd, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || seen[id.Name] {
			return true
		}
		seen[id.Name] = true
		if pkg.Scope().Lookup(id.Name) != nil {
			return true
		}
		for _, spec := range names[id.Name] {
			if d := resolve(spec); d != nil {
				objs = append(objs, types.NewPkgName(spec.Pos(), pkg, id.Name, d))
			}
		}
		if id.IsExported() {
			for _, d := range dots {
				if obj := d.Scope().Lookup(id.Name); obj != nil {
					objs = append(objs, obj)
				}
			}
		}
		return true
	})
	return objs, err
}

// Parse parses the declaration of fn, which has a body, at the positions that it has in
// the file set of the package.
func (s *Source) Parse(fn *types.Func) (*ast.FuncDecl, error) {
	name := int(fn.Pos()) - s.base
	if name < 0 || name >= len(s.src) {
		return nil, errors.New("declared in another file")
	}
	const clause = "package p;"
	start := lastFunc(s.src[:name])
	if start < 0 || s.base+start <= len(clause) {
		return nil, errors.New("no declaration")
	}
	end := s.bodyEnd(start)
	if end < 0 {
		return nil, errors.New("no body")
	}
	// In a file set of its own, the text gets the positions that it has in the other.
	fset := token.NewFileSet()
	base := s.base + start - len(clause)
	if base > 2 {
		fset.AddFile("", 1, base-2)
	}
	if fset.Base() != base {
		return nil, errors.New("too close to the start")
	}
	text := make([]byte, 0, len(clause)+end-start)
	text = append(append(text, clause...), s.src[start:end]...)
	f, err := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	if len(f.Decls) == 1 {
		if fd, ok := f.Decls[0].(*ast.FuncDecl); ok && fd.Name.Pos() == fn.Pos() && fd.Name.Name == fn.Name() && fd.Body != nil {
			return fd, nil
		}
	}
	return nil, errors.New("no body") // that is of another function
}

// lastFunc finds the last "func" at the start of a line of text.
func lastFunc(text []byte) int {
	for i := len(text) - 5; i >= 0; i-- {
		if string(text[i:i+4]) == "func" && (i == 0 || text[i-1] == '\n') && (text[i+4] == ' ' || text[i+4] == '\t' || text[i+4] == '(') {
			return i
		}
	}
	return -1
}

// bodyEnd finds the end of the first body from start on, where a declaration starts.
func (s *Source) bodyEnd(start int) int {
	next, ok := findBody(s.src, start)
	if ok {
		if next < 0 {
			return -1
		}
		end := skipBody(s.src, next)
		if end < 0 {
			return -1
		}
		return end + 1
	}
	// A source that findBody does not read.
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, "", s.src, parser.SkipObjectResolution)
	if f == nil {
		return -1
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
			if tf := fset.File(fd.Pos()); tf.Offset(fd.Pos()) == start {
				return tf.Offset(fd.End())
			}
		}
	}
	return -1
}
