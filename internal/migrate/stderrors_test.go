package migrate

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

var update = flag.Bool("update-stderrors", false, "rewrite stderrors.txt")

// TestStdErrors: stderrors.txt lists the exported functions and methods of the
// standard library that return an error, by the names errcheck gives them.
func TestStdErrors(t *testing.T) {
	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedTypes | packages.NeedSyntax | packages.NeedImports | packages.NeedDeps | packages.NeedFiles | packages.NeedCompiledGoFiles,
		// The list must not depend on where the test runs.
		Env: append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS="),
		ParseFile: func(fset *token.FileSet, name string, src []byte) (*ast.File, error) {
			f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok {
					fn.Body = nil
				}
			}
			return f, err
		},
	}, "std")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	add := func(obj types.Object) {
		fn, ok := obj.(*types.Func)
		if !ok || !fn.Exported() || strings.Contains(fn.FullName(), "[") {
			return
		}
		for v := range fn.Signature().Results().Variables() {
			if types.Identical(v.Type(), types.Universe.Lookup("error").Type()) {
				names[fn.FullName()] = true
			}
		}
	}
	for _, pkg := range pkgs {
		if slices.ContainsFunc(strings.Split(pkg.PkgPath, "/"), func(s string) bool { return s == "internal" || s == "vendor" }) {
			continue
		}
		scope := pkg.Types.Scope()
		for _, name := range scope.Names() {
			obj := scope.Lookup(name)
			if !obj.Exported() {
				continue
			}
			add(obj)
			if tn, ok := obj.(*types.TypeName); ok {
				typ := tn.Type()
				if !types.IsInterface(typ) {
					typ = types.NewPointer(typ)
				}
				for m := range types.NewMethodSet(typ).Methods() {
					add(m.Obj())
				}
			}
		}
	}
	want := strings.Join(slices.Sorted(maps.Keys(names)), "\n") + "\n"
	if *update {
		if err := os.WriteFile("stderrors.txt", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile("stderrors.txt")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("stderrors.txt is not what the standard library has: go test ./internal/migrate -run TestStdErrors -update-stderrors")
	}
}
