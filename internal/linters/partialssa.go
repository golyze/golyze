package linters

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"unsafe"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/ssa"

	"github.com/golyze/golyze/internal/importuse"
)

// ssaPackages is ssa.Program's map from type-checker packages to SSA packages,
// which CreatePackage fills and nothing exported can change.
var ssaPackages = func() reflect.StructField {
	f, ok := reflect.TypeFor[ssa.Program]().FieldByName("packages")
	if !ok || f.Type != reflect.TypeFor[map[*types.Package]*ssa.Package]() {
		panic(fmt.Sprintf("linters: ssa.Program.packages is %v; update partialSSA for this version of golang.org/x/tools", f.Type))
	}
	return f
}()

// partialSSA is buildssa's result, except that an imported package holds only the
// functions and variables that the package refers to, and the types whose methods it
// refers to, as the IR of staticcheck in buildir. The members of all imports were most of what buildssa
// allocates. It is for an analyzer that looks at the functions of the package only:
// one that asks an import for a member by name could miss it.
func partialSSA(pass *analysis.Pass) *buildssa.SSA {
	prog := ssa.NewProgram(pass.Fset, 0)
	prog.SetNoReturn(pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs).NoReturn)
	f := reflect.ValueOf(prog).Elem().FieldByIndex(ssaPackages.Index)
	packages := *(*map[*types.Package]*ssa.Package)(unsafe.Pointer(f.UnsafeAddr()))
	used := importuse.Referenced(pass)
	for _, p := range pass.Pkg.Imports() {
		if p == types.Unsafe {
			// Its scope holds builtins, which only types.Unsafe may.
			prog.CreatePackage(p, nil, nil, true)
			continue
		}
		part := types.NewPackage(p.Path(), p.Name())
		for _, obj := range used[p] {
			// The objects keep their parent scope: Insert sets it only when it
			// is nil.
			part.Scope().Insert(obj)
		}
		imported := prog.CreatePackage(part, nil, nil, true)
		imported.Pkg = p
		delete(packages, part)
		packages[p] = imported
	}
	pkg := prog.CreatePackage(pass.Pkg, pass.Files, pass.TypesInfo, false)
	pkg.Build()

	out := &buildssa.SSA{Pkg: pkg}
	var add func(fn *ssa.Function)
	add = func(fn *ssa.Function) {
		out.SrcFuncs = append(out.SrcFuncs, fn)
		for _, anon := range fn.AnonFuncs {
			add(anon)
		}
	}
	for _, file := range pass.Files {
		for _, d := range file.Decls {
			if d, ok := d.(*ast.FuncDecl); ok {
				add(prog.FuncValue(pass.TypesInfo.Defs[d.Name].(*types.Func)))
			}
		}
	}
	for _, lit := range pkg.Func("init").AnonFuncs {
		add(lit)
	}
	return out
}
