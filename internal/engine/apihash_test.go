package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func TestAPIHash(t *testing.T) {
	check := func(src string) *types.Package {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "p.go", "package p\n"+src, 0)
		if err != nil {
			t.Fatal(err)
		}
		pkg, err := new(types.Config).Check("example.com/p", fset, []*ast.File{f}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return pkg
	}
	for _, tc := range []struct {
		name string
		a, b string
		same bool
	}{
		{"declarations moved", "func F() {}\nvar V int\n", "var V int\n\n\nfunc F() {}\n", true},
		{"function body", "func F() int { return 1 }", "func F() int { return 2 }", true},
		{"unexported function", "func f(int) {}", "func f(string) {}", true},
		{"unexported variable", "var v int", "var v string", true},
		{"function parameter", "func F(int) {}", "func F(string) {}", false},
		{"function parameter's name", "func F(on bool) {}", "func F(enabled bool) {}", false},
		{"constraint spelled as an interface", "func F[T int | string]() {}", "func F[T interface{ int | string }]() {}", false},
		{"function result", "func F() int { return 0 }", "func F() {}", false},
		{"variadic", "func F(...int) {}", "func F([]int) {}", false},
		{"function name", "func F() {}", "func G() {}", false},
		{"variable type", "var V int", "var V string", false},
		{"variable or constant", "var V = 1", "const V = 1", false},
		{"constant value", "const C = 1", "const C = 2", false},
		{"constant type", "const C int = 1", "const C int64 = 1", false},
		{"method added", "type T struct{}", "type T struct{}\nfunc (T) M() {}", false},
		{"unexported method added", "type T struct{}", "type T struct{}\nfunc (T) m() {}", false},
		{"method receiver", "type T struct{}\nfunc (T) M() {}", "type T struct{}\nfunc (*T) M() {}", false},
		{"method signature", "type T struct{}\nfunc (T) M(int) {}", "type T struct{}\nfunc (T) M(string) {}", false},
		{"unexported field type", "type T struct{ x int }", "type T struct{ x string }", false},
		{"field tag", "type T struct{ X int `json:\"x\"` }", "type T struct{ X int `json:\"y\"` }", false},
		{"unexported type", "type t int", "type t string", false},
		{"defined or alias", "type A int", "type A = int", false},
		{"alias target", "type A = int", "type A = string", false},
		{"alias of named types", "type T1 struct{}\ntype T2 struct{}\ntype A = T1", "type T1 struct{}\ntype T2 struct{}\ntype A = T2", false},
		{"type parameter constraint", "type L[T any] []T", "type L[T comparable] []T", false},
		{"function type parameter", "func F[T any]() {}", "func F[T comparable]() {}", false},
		{"interface method", "type I interface{ M() }", "type I interface{ M(int) }", false},
		{"embedded interface spelled out", "type I interface{ M() }\ntype J interface{ I }", "type I interface{ M() }\ntype J interface{ M() }", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notStd := func(*types.Package) bool { return false }
			ha, _ := apiHash(check(tc.a), newObjectHasher(notStd), false)
			hb, _ := apiHash(check(tc.b), newObjectHasher(notStd), false)
			if (ha == hb) != tc.same {
				t.Errorf("same hash: got %v, want %v", ha == hb, tc.same)
			}
		})
	}
}
