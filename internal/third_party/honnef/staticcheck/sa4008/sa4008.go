package sa4008

import (
	"go/ast"

	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/lint"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/ir"
	"honnef.co/go/tools/internal/passes/buildir"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
)

var SCAnalyzer = lint.InitializeAnalyzer(&lint.Analyzer{
	Analyzer: &analysis.Analyzer{
		Name:     "SA4008",
		Run:      run,
		Requires: []*analysis.Analyzer{inspect.Analyzer, buildir.Analyzer},
	},
	Doc: &lint.RawDocumentation{
		Title: `The variable in the loop condition never changes, are you incrementing the wrong variable?`,
		Text: `For example:

	for i := 0; i < 10; j++ { ... }

This may also occur when a loop can only execute once because of unconditional
control flow that terminates the loop. For example, when a loop body contains an
unconditional break, return, or panic:

	func f() {
		panic("oops")
	}
	func g() {
		for i := 0; i < 10; i++ {
			// f unconditionally calls panic, which means "i" is
			// never incremented.
			f()
		}
	}`,
		Since:    "2017.1",
		Severity: lint.SeverityWarning,
		MergeIf:  lint.MergeIfAll,
	},
})

var Analyzer = SCAnalyzer.Analyzer

func run(pass *analysis.Pass) (any, error) {
	for _, fn := range pass.ResultOf[buildir.Analyzer].(*buildir.IR).SrcFuncs {
		source := fn.Source()
		if source == nil {
			continue
		}
		for node := range code.Within(pass, source, (*ast.ForStmt)(nil)) {
			loop := node.(*ast.ForStmt)
			if loop.Init == nil || loop.Cond == nil || loop.Post == nil {
				continue
			}
			init, ok := loop.Init.(*ast.AssignStmt)
			if !ok || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
				continue
			}
			cond, ok := loop.Cond.(*ast.BinaryExpr)
			if !ok {
				continue
			}
			x, ok := cond.X.(*ast.Ident)
			if !ok {
				continue
			}
			lhs, ok := init.Lhs[0].(*ast.Ident)
			if !ok {
				continue
			}
			if pass.TypesInfo.ObjectOf(x) != pass.TypesInfo.ObjectOf(lhs) {
				continue
			}
			if _, ok := loop.Post.(*ast.IncDecStmt); !ok {
				continue
			}

			v, isAddr := fn.ValueForExpr(cond.X)
			if v == nil || isAddr {
				continue
			}
			switch v.(type) {
			case *ir.Phi:
				continue
			case *ir.Load:
				continue
			}
			report.Report(pass, cond, "variable in loop condition never changes")
		}
	}
	return nil, nil
}
