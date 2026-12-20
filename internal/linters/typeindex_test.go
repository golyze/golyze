package linters

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"honnef.co/go/tools/golyze/typeindex"
)

// TestSharedTypeindex checks that staticcheck's index answers through the
// one x/tools builds: if x/tools' Index changes its methods, Shared stops
// matching and every staticcheck check that needs the index fails.
func TestSharedTypeindex(t *testing.T) {
	const src = `package p

import "strings"

func f(s string) bool { return strings.HasPrefix(s, "a") || g() }

func g() bool { return strings.HasPrefix("b", "c") }
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{},
		Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances: map[*ast.Ident]types.Instance{}, Implicits: map[ast.Node]types.Object{},
	}
	pkg, err := (&types.Config{Importer: importer.Default()}).Check("p", fset, []*ast.File{file}, info)
	if err != nil {
		t.Fatal(err)
	}
	pass := &analysis.Pass{
		Fset: fset, Files: []*ast.File{file}, Pkg: pkg, TypesInfo: info,
		ResultOf: map[*analysis.Analyzer]any{inspect.Analyzer: inspector.New([]*ast.File{file})},
	}
	shared, err := xtoolsTypeindex.Run(pass)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(typeindex.Analyzer.Requires, xtoolsTypeindex) {
		t.Fatalf("staticcheck's typeindex requires %v, not x/tools' typeindex", typeindex.Analyzer.Requires)
	}
	pass.ResultOf[xtoolsTypeindex] = shared
	res, err := typeindex.Analyzer.Run(pass)
	if err != nil {
		t.Fatal(err)
	}
	ix := res.(*typeindex.Index)

	hasPrefix := ix.Object("strings", "HasPrefix")
	if hasPrefix == nil {
		t.Fatal(`Object("strings", "HasPrefix") = nil`)
	}
	if n := count(ix.Calls(hasPrefix)); n != 2 {
		t.Errorf("Calls(strings.HasPrefix) gave %d calls, want 2", n)
	}
	g := pkg.Scope().Lookup("g")
	if n := count(ix.Uses(g)); n != 1 {
		t.Errorf("Uses(g) gave %d uses, want 1", n)
	}
	if _, ok := ix.Def(g); !ok {
		t.Error("Def(g) found no definition")
	}
	if !ix.Used(g) || ix.Used(pkg.Scope().Lookup("f")) {
		t.Error("Used: want g used and f not")
	}
}

func count[T any](seq func(func(T) bool)) int {
	n := 0
	for range seq {
		n++
	}
	return n
}
