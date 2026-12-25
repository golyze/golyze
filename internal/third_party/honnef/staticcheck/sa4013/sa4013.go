package sa4013

import (
	"go/ast"

	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/edit"
	"honnef.co/go/tools/analysis/lint"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/pattern"

	"golang.org/x/tools/go/analysis"
)

var SCAnalyzer = lint.InitializeAnalyzer(&lint.Analyzer{
	Analyzer: &analysis.Analyzer{
		Name:     "SA4013",
		Run:      run,
		Requires: code.RequiredAnalyzers,
	},
	Doc: &lint.RawDocumentation{
		Title:    `Negating a boolean twice (\'!!b\') is the same as writing \'b\'. This is either redundant, or a typo.`,
		Since:    "2017.1",
		Severity: lint.SeverityWarning,
		MergeIf:  lint.MergeIfAny,
	},
})

var Analyzer = SCAnalyzer.Analyzer

var checkDoubleNegationQ = pattern.MustParse(`(UnaryExpr "!" single@(UnaryExpr "!" x))`)

func run(pass *analysis.Pass) (any, error) {
	for node := range code.Matches(pass, checkDoubleNegationQ) {
		// Not m.State["x"], which has lost the parentheses that a && !!(b || c)
		// needs.
		outer := node.(*ast.UnaryExpr)
		inner := ast.Unparen(outer.X).(*ast.UnaryExpr)
		operand, single := inner.X, ast.Expr(inner)
		// Without the parentheses around the inner negation, T{}.ok does not parse
		// in the header of an if, for or switch.
		if _, ok := outer.X.(*ast.ParenExpr); ok && hasCompositeLit(operand) {
			single = outer.X
			if _, ok := operand.(*ast.ParenExpr); !ok {
				operand = &ast.ParenExpr{X: operand}
			}
		}
		// The fix that keeps the value comes first, which golyze applies.
		report.Report(pass, node, "negating a boolean twice has no effect; is this a typo?", report.Fixes(
			edit.Fix("Remove double negation", edit.ReplaceWithNode(pass.Fset, node, operand)),
			edit.Fix("Turn into single negation", edit.ReplaceWithNode(pass.Fset, node, single))))
	}
	return nil, nil
}

func hasCompositeLit(x ast.Expr) bool {
	found := false
	ast.Inspect(x, func(n ast.Node) bool {
		_, ok := n.(*ast.CompositeLit)
		found = found || ok
		return !found
	})
	return found
}
