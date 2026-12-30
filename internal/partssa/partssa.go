// Package partssa builds go/ssa's form of a package with only what the package refers to
// of its imports. The members of all imports are most of what buildssa allocates.
package partssa

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"unsafe"

	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"
)

// ssaPackages is ssa.Program's map from type-checker packages to SSA packages,
// which CreatePackage fills and nothing exported can change.
var ssaPackages = func() reflect.StructField {
	f, ok := reflect.TypeFor[ssa.Program]().FieldByName("packages")
	if !ok || f.Type != reflect.TypeFor[map[*types.Package]*ssa.Package]() {
		panic(fmt.Sprintf("partssa: ssa.Program.packages is %v; update Build for this version of golang.org/x/tools", f.Type))
	}
	return f
}()

// Source is what to build.
type Source struct {
	Fset     *token.FileSet
	Pkg      *types.Package
	Files    []*ast.File
	Info     *types.Info
	NoReturn func(*types.Func) bool
	// Imports are the packages to make, and Used what each has.
	Imports []*types.Package
	Used    map[*types.Package][]types.Object
	// Part: the files are not all of the package, so its initialization is left out.
	Part bool
	// Undeclared are the package's own functions, methods and variables that the files
	// refer to but do not declare. The functions get no body.
	Undeclared []types.Object
}

// Build returns buildssa's result, except that an imported package holds only what
// s.Used says. It is for an analyzer that looks at the functions of the package only:
// one that asks an import for a member by name could miss it.
func Build(s Source) *buildssa.SSA {
	mode := ssa.BuilderMode(0)
	if s.Part {
		mode = ssa.BareInits // else each package that s.Pkg imports has to be there
	}
	prog := ssa.NewProgram(s.Fset, mode)
	prog.SetNoReturn(s.NoReturn)
	f := reflect.ValueOf(prog).Elem().FieldByIndex(ssaPackages.Index)
	packages := *(*map[*types.Package]*ssa.Package)(unsafe.Pointer(f.UnsafeAddr()))
	for _, p := range s.Imports {
		if p == types.Unsafe {
			// Its scope holds builtins, which only types.Unsafe may.
			prog.CreatePackage(p, nil, nil, true)
			continue
		}
		part := types.NewPackage(p.Path(), p.Name())
		for _, obj := range s.Used[p] {
			// The objects keep their parent scope: Insert sets it only when it
			// is nil.
			part.Scope().Insert(obj)
		}
		imported := prog.CreatePackage(part, nil, nil, true)
		imported.Pkg = p
		delete(packages, part)
		packages[p] = imported
	}
	files := s.Files
	if len(s.Undeclared) > 0 {
		files = append(slices.Clip(files), declare(s.Undeclared, s.Info))
	}
	pkg := prog.CreatePackage(s.Pkg, files, s.Info, false)
	pkg.Build()

	out := &buildssa.SSA{Pkg: pkg}
	var add func(fn *ssa.Function)
	add = func(fn *ssa.Function) {
		out.SrcFuncs = append(out.SrcFuncs, fn)
		for _, anon := range fn.AnonFuncs {
			add(anon)
		}
	}
	for _, file := range s.Files {
		for _, d := range file.Decls {
			if d, ok := d.(*ast.FuncDecl); ok {
				add(prog.FuncValue(s.Info.Defs[d.Name].(*types.Func)))
			}
		}
	}
	for _, lit := range pkg.Func("init").AnonFuncs {
		add(lit)
	}
	return out
}

// declare makes declarations of objs without types, values or bodies, for CreatePackage
// to make members of.
func declare(objs []types.Object, info *types.Info) *ast.File {
	f := &ast.File{Name: ast.NewIdent("_")}
	for _, obj := range objs {
		id := &ast.Ident{Name: obj.Name(), NamePos: obj.Pos()}
		info.Defs[id] = obj
		switch obj := obj.(type) {
		case *types.Func:
			d := &ast.FuncDecl{Name: id, Type: &ast.FuncType{Params: &ast.FieldList{}}}
			if obj.Signature().Recv() != nil {
				d.Recv = &ast.FieldList{}
			}
			f.Decls = append(f.Decls, d)
		case *types.Var:
			f.Decls = append(f.Decls, &ast.GenDecl{Tok: token.VAR, Specs: []ast.Spec{&ast.ValueSpec{Names: []*ast.Ident{id}}}})
		}
	}
	return f
}
