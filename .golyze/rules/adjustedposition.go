package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

// AdjustedPosition is the rule local/adjustedposition.
var AdjustedPosition = &analysis.Analyzer{
	Name: "adjustedposition",
	Doc:  "report calls of (*token.FileSet).Position, which follows //line directives",
	Run: func(pass *analysis.Pass) (any, error) {
		// No directive changes the offset.
		offsets := map[ast.Expr]bool{}
		for n := range inspector.New(pass.Files).PreorderSeq((*ast.SelectorExpr)(nil)) {
			if sel := n.(*ast.SelectorExpr); sel.Sel.Name == "Offset" {
				offsets[sel.X] = true
			}
		}
		return calls(
			"Position follows //line directives without saying so. Use PositionFor, with false for the place in the file that golyze reads.",
			"Pass true when the place that a //line directive names is wanted.",
			func(pass *analysis.Pass, call *ast.CallExpr) bool {
				return callee(pass, call) == "(*go/token.FileSet).Position" && !offsets[call]
			},
		)(pass)
	},
}
