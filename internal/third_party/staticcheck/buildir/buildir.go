// Package buildir replaces the Run function of staticcheck's IR builder
// (honnef.co/go/tools/internal/passes/buildir, MIT, see
// ../LICENSE); see ../README.md.
package buildir

import (
	"fmt"
	"go/ast"
	"go/types"
	"reflect"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/go/types/typeutil"
	"honnef.co/go/tools/staticcheck/sa4006"

	"github.com/golyze/golyze/internal/importuse"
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

// syntaxField is the declaration ir.Function builds its body from.
var syntaxField = func() reflect.StructField {
	f, ok := reflect.TypeFor[ir.Function]().FieldByName("syntax")
	if !ok || f.Type != reflect.TypeFor[ast.Node]() {
		panic(fmt.Sprintf("staticcheck/buildir: ir.Function.syntax is %v; update skipGenerated for this version of honnef.co/go/tools", f.Type))
	}
	return f
}()

// noReturnType is the type of ctrlflow's fact.
var noReturnType = reflect.TypeOf(ctrlflow.Analyzer.FactTypes[0]).Elem()

func init() { Analyzer.Run = run }

// skipBodies turns skipGenerated and skipUnread off for the test that compares facts.
var skipBodies = true

// run is upstream's, except that an imported package's IR holds only the
// package-level functions and variables the package refers to, and the
// types whose methods it refers to. Upstream creates a member for every
// object in every direct import, most never referred to: 43% of buildir's
// allocation on large repositories. Members are found only through the
// objects the source refers to (see ir.Program.packageLevelMember), and a
// method outside them is created on demand as for an indirect import.
// And functions in generated files get no body, unless facts need one (see
// skipGenerated), nor do those that no analyzer of the run needs (see Needs).
func run(pass *analysis.Pass) (any, error) {
	cfgs := pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs)
	prog := ir.NewProgram(pass.Fset, ir.GlobalDebug)
	noReturn := cfgs.NoReturn
	if importuse.Apart(pass.Files) {
		// ctrlflow knows of the others in the package only when they are called in a
		// statement of their own, and of all when it sees the package.
		noReturn = func(fn *types.Func) bool {
			return cfgs.NoReturn(fn) || fn.Pkg() == pass.Pkg && pass.ImportObjectFact(fn, reflect.New(noReturnType).Interface().(analysis.Fact))
		}
	}
	prog.SetNoReturn(noReturn)

	used := importuse.Referenced(pass)
	imports := pass.Pkg.Imports()
	for p := range used {
		// The files of a function that is analyzed apart from its package can refer to
		// an import that the check of the rest of the package went without.
		if !slices.Contains(imports, p) {
			imports = append(slices.Clip(imports), p)
		}
	}
	for _, p := range imports {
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
	for _, obj := range importuse.Undeclared(pass) {
		irpkg.Declare(obj)
	}
	if skipBodies {
		skipGenerated(pass, irpkg)
		skipUnread(pass, irpkg, noReturn)
	}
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

// skipGenerated leaves the functions of generated files with their
// parameters only, as for a function declared without a body. golyze drops
// every diagnostic in a file with the `// Code generated ... DO NOT EDIT.`
// header (report.GeneratedStrict), so the checks need no IR there; a file
// with line directives is kept, since its positions name other files. The
// facts on the IR need some of these bodies: nilness reads the body of a
// function with a pointer-like result, purity that of a function whose
// results exist and whose receiver and parameters are all basic, and a
// generic function's instances are built from its declaration. Everything
// else both read only after deciding from the signature alone. Some checks
// report a call for what the function does that it calls (see ReadsCallees).
// The initializers of package-level variables in these files are left out
// of the package's init function: no fact is computed from it, and the
// checks on it report where the initializer is.
func skipGenerated(pass *analysis.Pass, irpkg *ir.Package) {
	decls, values := map[*ast.FuncDecl]bool{}, map[ast.Expr]bool{}
	for _, f := range pass.Files {
		if !ast.IsGenerated(f) || hasLineDirective(f) {
			continue
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				decls[d] = true
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if spec, ok := spec.(*ast.ValueSpec); ok {
						for _, v := range spec.Values {
							values[v] = true
						}
					}
				}
			}
		}
	}
	if len(decls) == 0 && len(values) == 0 {
		return
	}
	irpkg.SkipInit = func(rhs ast.Expr) bool { return values[rhs] }
	read := readAsCallee(pass)
	for _, fn := range irpkg.Functions {
		fd, ok := fn.Syntax().(*ast.FuncDecl)
		if !ok || fd.Body == nil || !decls[fd] || needsBody(fn.Signature) || read(fd) {
			continue
		}
		dropBody(fn, fd)
	}
}

// dropBody has the IR of fn built as if its declaration fd had no body.
func dropBody(fn *ir.Function, fd *ast.FuncDecl) {
	bodiless := *fd
	bodiless.Body = nil
	f := reflect.ValueOf(fn).Elem().FieldByIndex(syntaxField.Index)
	reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem().Set(reflect.ValueOf(ast.Node(&bodiless)))
}

func hasLineDirective(f *ast.File) bool {
	for _, g := range f.Comments {
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//line ") || strings.HasPrefix(c.Text, "/*line ") {
				return true
			}
		}
	}
	return false
}

// needsBody reports whether a fact may be computed from the body of a
// function with signature sig.
func needsBody(sig *types.Signature) bool {
	if sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return true
	}
	for v := range sig.Results().Variables() {
		if typeutil.MaybePointerLike(v.Type()) {
			return true
		}
	}
	if sig.Results().Len() == 0 {
		return false
	}
	if r := sig.Recv(); r != nil && !isBasic(r.Type()) {
		return false
	}
	for v := range sig.Params().Variables() {
		if !isBasic(v.Type()) {
			return false
		}
	}
	return true
}

// isBasic is purity's test of a parameter's type.
func isBasic(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return true
	case *types.Struct:
		for f := range u.Fields() {
			if !isBasic(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}
