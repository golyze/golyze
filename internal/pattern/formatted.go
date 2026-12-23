package pattern

import (
	"errors"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"reflect"
	"slices"

	"golang.org/x/tools/go/ast/inspector"
)

// gofmtCanBreak reports whether the code n has a part around which gofmt drops
// parentheses that the parser needs: a function type, as in
// []func() (func())(x), or a literal of a generic type, as in
// for range (Set[int]{1}) {}.
func gofmtCanBreak(n ast.Node) bool {
	found := false
	var own *ast.FuncType // of a function with a body, which needs none
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			own = n.Type
		case *ast.FuncLit:
			own = n.Type
		case *ast.FuncType:
			found = found || n != own
		case *ast.CompositeLit:
			switch ast.Unparen(n.Type).(type) {
			case *ast.IndexExpr, *ast.IndexListExpr:
				found = true
			}
		}
		return !found
	})
	return found
}

// staysFormatted returns an error unless the code around the node at means the
// same after gofmt when text replaces what is from start to end. It asks gofmt,
// since where that drops parentheses depends on its version.
func (s *source) staysFormatted(at inspector.Cursor, start, end token.Pos, text string) error {
	for ; ; at = at.Parent() {
		before, after := "package p\n", "\n"
		switch at.Node().(type) {
		case nil, *ast.File:
			return nil
		case ast.Decl:
		case *ast.CaseClause, *ast.CommClause:
			continue
		case ast.Stmt:
			if _, i := at.ParentEdge(); i < 0 {
				continue // the header of a statement, or a body
			}
			before, after = before+"func _() {\n", "\n}\n"
		default:
			continue
		}
		n := at.Node()
		code := []byte(before + s.between(n.Pos(), start) + text + s.between(end, n.End()) + after)
		want := shape(code)
		if want == nil {
			return errors.New("the code around it is not Go code with the fix")
		}
		if formatted, err := format.Source(code); err != nil || !slices.Equal(want, shape(formatted)) {
			return errors.New("gofmt would drop parentheses that the code needs")
		}
		return nil
	}
}

// shape lists the nodes of a file with the names in it, without parentheses.
// It is nil for code that does not parse.
func shape(code []byte) []string {
	f, err := parser.ParseFile(token.NewFileSet(), "", code, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	list := []string{"file"}
	var skipped []bool
	ast.Inspect(f, func(n ast.Node) bool {
		if n == nil {
			if !skipped[len(skipped)-1] {
				list = append(list, "end")
			}
			skipped = skipped[:len(skipped)-1]
			return true
		}
		skip := false
		switch n.(type) {
		case *ast.ParenExpr, *ast.EmptyStmt: // gofmt also drops a lone semicolon
			skip = true
		}
		skipped = append(skipped, skip)
		if id, ok := n.(*ast.Ident); ok {
			list = append(list, id.Name)
		} else if !skip {
			list = append(list, reflect.TypeOf(n).Elem().Name())
		}
		return true
	})
	return list
}
