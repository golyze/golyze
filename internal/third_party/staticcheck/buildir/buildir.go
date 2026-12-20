// Package buildir replaces the Run function of staticcheck's IR builder
// (honnef.co/go/tools/internal/passes/buildir, v0.8.2, MIT, see
// ../LICENSE); see ../README.md.
package buildir

import (
	"fmt"
	"go/types"
	"reflect"
	"unsafe"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/staticcheck/sa4006"
)

// Analyzer is upstream's buildir analyzer, which is internal to staticcheck.
var Analyzer = func() *analysis.Analyzer {
	for _, r := range sa4006.Analyzer.Requires {
		if r.Name == "buildir" {
			return r
		}
	}
	panic("staticcheck/buildir: SA4006 no longer requires buildir")
}()

// packagesField is ir.Program's map from type-checker packages to IR
// packages, which CreatePackage fills and nothing exported can change.
var packagesField = func() reflect.StructField {
	f, ok := reflect.TypeFor[ir.Program]().FieldByName("packages")
	if !ok || f.Type != reflect.TypeFor[map[*types.Package]*ir.Package]() {
		panic(fmt.Sprintf("staticcheck/buildir: ir.Program.packages is %v; update rekey for this version of honnef.co/go/tools", f.Type))
	}
	return f
}()

func init() { Analyzer.Run = run }

// run is upstream's, except that an imported package's IR holds only the
// package-level functions and variables the package refers to, and the
// types whose methods it refers to. Upstream creates a member for every
// object in every direct import, most never referred to: 43% of buildir's
// allocation on large repositories. Members are found only through the
// objects the source refers to (see ir.Program.packageLevelMember), and a
// method outside them is created on demand as for an indirect import.
func run(pass *analysis.Pass) (any, error) {
	cfgs := pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs)
	prog := ir.NewProgram(pass.Fset, ir.GlobalDebug)
	prog.SetNoReturn(cfgs.NoReturn)

	used := referenced(pass)
	for _, p := range pass.Pkg.Imports() {
		if p == types.Unsafe {
			// Its scope holds builtins, which only types.Unsafe may.
			prog.CreatePackage(p, nil, nil, true)
			continue
		}
		part := types.NewPackage(p.Path(), p.Name())
		for _, obj := range used[p] {
			// The objects keep their parent scope: Insert sets it only
			// when it is nil.
			part.Scope().Insert(obj)
		}
		irp := prog.CreatePackage(part, nil, nil, true)
		irp.Pkg = p
		rekey(prog, part, p)
	}

	irpkg := prog.CreatePackage(pass.Pkg, pass.Files, pass.TypesInfo, false)
	irpkg.Build()

	var addAnons func(f *ir.Function)
	funcs := make([]*ir.Function, len(irpkg.Functions))
	copy(funcs, irpkg.Functions)
	addAnons = func(f *ir.Function) {
		for _, anon := range f.AnonFuncs {
			funcs = append(funcs, anon)
			addAnons(anon)
		}
	}
	for _, fn := range irpkg.Functions {
		addAnons(fn)
	}
	res := reflect.New(Analyzer.ResultType.Elem())
	res.Elem().FieldByName("Pkg").Set(reflect.ValueOf(irpkg))
	res.Elem().FieldByName("SrcFuncs").Set(reflect.ValueOf(funcs))
	return res.Interface(), nil
}

// referenced returns, per imported package, the package-level functions
// and variables the package refers to, and the type names of the methods
// it refers to.
func referenced(pass *analysis.Pass) map[*types.Package][]types.Object {
	seen := map[types.Object]bool{}
	out := map[*types.Package][]types.Object{}
	add := func(obj types.Object) {
		if obj.Pkg() == nil || obj.Pkg() == pass.Pkg || obj.Parent() != obj.Pkg().Scope() || seen[obj] {
			return
		}
		seen[obj] = true
		out[obj.Pkg()] = append(out[obj.Pkg()], obj)
	}
	for _, obj := range pass.TypesInfo.Uses {
		switch obj := obj.(type) {
		case *types.Func:
			obj = obj.Origin()
			recv := obj.Signature().Recv()
			if recv == nil {
				add(obj)
				continue
			}
			t := recv.Type()
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			if n, ok := types.Unalias(t).(*types.Named); ok {
				add(n.Origin().Obj())
			}
		case *types.Var:
			add(obj)
		}
	}
	return out
}

// rekey moves the IR package created for from to the key to.
func rekey(prog *ir.Program, from, to *types.Package) {
	f := reflect.ValueOf(prog).Elem().FieldByIndex(packagesField.Index)
	m := reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
	m.SetMapIndex(reflect.ValueOf(to), m.MapIndex(reflect.ValueOf(from)))
	m.SetMapIndex(reflect.ValueOf(from), reflect.Value{})
}

// SrcFuncs returns the source functions of the package's IR, as upstream's
// result, whose type is internal to staticcheck, holds them.
func SrcFuncs(pass *analysis.Pass) []*ir.Function {
	return reflect.ValueOf(pass.ResultOf[Analyzer]).Elem().FieldByName("SrcFuncs").Interface().([]*ir.Function)
}

// Pkg returns the package's IR, as upstream's result holds it.
func Pkg(pass *analysis.Pass) *ir.Package {
	return reflect.ValueOf(pass.ResultOf[Analyzer]).Elem().FieldByName("Pkg").Interface().(*ir.Package)
}
