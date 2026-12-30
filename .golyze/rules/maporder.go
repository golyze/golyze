package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/analysis"
)

// MapOrder is the rule local/maporder. It leaves out a return below a comparison with ==,
// which picks one entry whatever the order, and errors passed on as they are: to sort for
// the sake of which failure to read a file comes first is not worth it.
var MapOrder = &analysis.Analyzer{
	Name: "maporder",
	Doc:  "report results that depend on the order of a map",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				loop, ok := n.(*ast.RangeStmt)
				if !ok {
					return true
				}
				t := pass.TypesInfo.TypeOf(loop.X)
				if t == nil {
					return true
				}
				if _, ok := t.Underlying().(*types.Map); ok {
					checkReturns(pass, loop)
				}
				return true
			})
		}
		return nil, nil
	},
}

// checkReturns reports the returns in a loop over a map that have a value of the loop.
func checkReturns(pass *analysis.Pass, loop *ast.RangeStmt) {
	ast.Inspect(loop.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfStmt:
			if cond, ok := n.Cond.(*ast.BinaryExpr); ok && cond.Op == token.EQL {
				return false
			}
		case *ast.ReturnStmt:
			for _, result := range n.Results {
				if usesLoop(pass, loop, result) {
					pass.Report(analysis.Diagnostic{Pos: n.Pos(), End: n.End(), Message: "The order of a map differs between runs, so what this returns does too when several entries get here. Range over slices.Sorted(maps.Keys(m))."})
					break
				}
			}
		}
		return true
	})
}

// usesLoop reports whether an expression has the key or the value of the loop.
func usesLoop(pass *analysis.Pass, loop *ast.RangeStmt, expr ast.Expr) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			obj := pass.TypesInfo.Uses[id]
			for _, v := range []ast.Expr{loop.Key, loop.Value} {
				if v, ok := v.(*ast.Ident); ok && obj != nil && pass.TypesInfo.Defs[v] == obj {
					found = true
				}
			}
		}
		return !found
	})
	return found
}
