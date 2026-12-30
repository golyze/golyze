package buildir

import (
	"bytes"
	"go/ast"
	"go/token"
	"go/types"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
	"honnef.co/go/tools/go/ir"
)

// TestBuildInParallel compares the IR of large packages when several goroutines build it
// with that of one goroutine.
func TestBuildInParallel(t *testing.T) {
	fset := token.NewFileSet()
	const mode = packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports | packages.NeedTypes | packages.NeedTypesSizes | packages.NeedSyntax | packages.NeedTypesInfo
	pkgs, err := packages.Load(&packages.Config{Mode: mode, Fset: fset}, "go/types", "net/http")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			t.Fatal(p.Errors)
		}
		build := func(procs int) string {
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(procs))
			prog := ir.NewProgram(fset, ir.GlobalDebug)
			seen := map[*types.Package]bool{}
			var add func(from []*types.Package)
			add = func(from []*types.Package) {
				for _, dep := range from {
					if !seen[dep] {
						seen[dep] = true
						add(dep.Imports())
						prog.CreatePackage(dep, nil, nil, true)
					}
				}
			}
			add(p.Types.Imports())
			pkg := prog.CreatePackage(p.Types, p.Syntax, p.TypesInfo, false)
			if len(pkg.Functions) < 600 {
				t.Errorf("%s has %d functions, too few for several goroutines", p.PkgPath, len(pkg.Functions))
			}
			pkg.Build()
			var out bytes.Buffer
			var write func(fn *ir.Function)
			write = func(fn *ir.Function) {
				ir.WriteFunction(&out, fn)
				for _, anon := range fn.AnonFuncs {
					write(anon)
				}
			}
			for _, fn := range pkg.Functions {
				write(fn)
			}
			return out.String()
		}
		want := strings.Split(build(1), "\n")
		for range 3 {
			got := strings.Split(build(8), "\n")
			if len(got) != len(want) {
				t.Fatalf("%s: %d lines, not %d", p.PkgPath, len(got), len(want))
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("%s: line %d: %q, not %q", p.PkgPath, i, got[i], want[i])
				}
			}
		}
	}
}

// TestPanicInParallel checks that a panic of one goroutine reaches the caller.
func TestPanicInParallel(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	fset := token.NewFileSet()
	pkgs, err := packages.Load(&packages.Config{Mode: packages.LoadSyntax, Fset: fset}, "go/types")
	if err != nil {
		t.Fatal(err)
	}
	p := pkgs[0]
	prog := ir.NewProgram(fset, ir.GlobalDebug)
	for _, dep := range p.Types.Imports() {
		prog.CreatePackage(dep, nil, nil, true)
	}
	prog.SetNoReturn(func(*types.Func) bool { panic("no answer") })
	defer func() {
		if r := recover(); r != "no answer" {
			t.Errorf("recovered %v", r)
		}
	}()
	prog.CreatePackage(p.Types, []*ast.File(p.Syntax), p.TypesInfo, false).Build()
	t.Error("did not panic")
}
