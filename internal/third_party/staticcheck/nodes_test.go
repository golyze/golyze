package staticcheck_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"honnef.co/go/tools/analysis/code"
)

// TestNodeLists compares what the checks go over with what go/ast does.
func TestNodeLists(t *testing.T) {
	names, err := filepath.Glob("../unused/*.go")
	if err != nil || len(names) < 3 {
		t.Fatalf("%d files, %v", len(names), err)
	}
	const more = `package unused

var x = func() int { for { return 1 } }

func _() {
	func() *struct{ f int } { a := 1; _ = a; return nil }().f = 1
	func() { for range 3 { switch { } } }()
}
`
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range append(names, "more.go") {
		var src any
		if name == "more.go" {
			src = more
		}
		f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	// Preorder goes by the order of the files, and Within by their positions.
	files[0], files[2] = files[2], files[0]
	seen, unseen := files[1:], files[0]
	pass := &analysis.Pass{Fset: fset, Files: seen, ResultOf: map[*analysis.Analyzer]any{inspect.Analyzer: inspector.New(seen)}}
	walk := func(root ast.Node, types []ast.Node) (out []ast.Node) {
		ast.Inspect(root, func(n ast.Node) bool {
			if slices.ContainsFunc(types, func(t ast.Node) bool { return reflect.TypeOf(t) == reflect.TypeOf(n) }) {
				out = append(out, n)
			}
			return true
		})
		return out
	}
	for _, types := range [][]ast.Node{
		{(*ast.CallExpr)(nil)},
		{(*ast.Ident)(nil), (*ast.File)(nil)},
		{(*ast.File)(nil), (*ast.FuncDecl)(nil), (*ast.SelectorExpr)(nil), (*ast.CompositeLit)(nil)},
		{(*ast.BadStmt)(nil)},
		{(*ast.BinaryExpr)(nil), (*ast.BinaryExpr)(nil)},
	} {
		var got, want []ast.Node
		code.Preorder(pass, func(n ast.Node) { got = append(got, n) }, types...)
		for _, f := range seen {
			want = append(want, walk(f, types)...)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%T: %d nodes, not the %d of go/ast", types[0], len(got), len(want))
		}
	}
	functions := 0
	for _, f := range files {
		for _, root := range walk(f, []ast.Node{(*ast.FuncDecl)(nil), (*ast.FuncLit)(nil), (*ast.BlockStmt)(nil), (*ast.RangeStmt)(nil)}) {
			functions++
			for _, types := range [][]ast.Node{
				{(*ast.AssignStmt)(nil), (*ast.IncDecStmt)(nil)},
				{(*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)},
				{(*ast.ForStmt)(nil), (*ast.RangeStmt)(nil), (*ast.SwitchStmt)(nil)},
				{(*ast.GoStmt)(nil)},
			} {
				var want []ast.Node
				if f != unseen {
					want = walk(root, types)
				}
				if got := slices.Collect(code.Within(pass, root, types...)); !slices.Equal(got, want) {
					t.Errorf("%s: %T: %d nodes, not the %d of go/ast", fset.Position(root.Pos()), types[0], len(got), len(want))
				}
			}
		}
	}
	if functions < 100 {
		t.Errorf("only %d functions", functions)
	}
}
