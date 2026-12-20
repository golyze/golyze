// Package sa1012 is a copy of honnef.co/go/tools/staticcheck/sa1012 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package sa1012

import (
	"go/ast"
	"go/types"

	"github.com/wadackel/golyze/internal/third_party/staticcheck/match"
	"honnef.co/go/tools/analysis/edit"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/go/types/typeutil"
	"honnef.co/go/tools/pattern"
	upstream "honnef.co/go/tools/staticcheck/sa1012"

	"golang.org/x/tools/go/analysis"
)

func init() { upstream.Analyzer.Run = run }

var checkNilContextQ = pattern.MustParse(`(CallExpr fun@(Symbol _) (Builtin "nil"):_)`)

func run(pass *analysis.Pass) (any, error) {
	todo := &ast.CallExpr{
		Fun: edit.Selector("context", "TODO"),
	}
	bg := &ast.CallExpr{
		Fun: edit.Selector("context", "Background"),
	}
	// golyze: the pattern needs nil as the first argument.
	nilFirst := func(node ast.Node) bool {
		args := node.(*ast.CallExpr).Args
		return len(args) > 0 && match.IsIdent(args[0], "nil")
	}
	for node, m := range match.Matches(pass, checkNilContextQ, nilFirst) {
		call := node.(*ast.CallExpr)
		fun, ok := m.State["fun"].(*types.Func)
		if !ok {
			// it might also be a builtin
			continue
		}
		sig := fun.Type().(*types.Signature)
		if sig.Params().Len() == 0 {
			// Our CallExpr might've matched a method expression, like
			// (*T).Foo(nil) – here, nil isn't the first argument of
			// the Foo method, but the method receiver.
			continue
		}
		if !typeutil.IsTypeWithName(sig.Params().At(0).Type(), "context.Context") {
			continue
		}
		report.Report(pass, call.Args[0],
			"do not pass a nil Context, even if a function permits it; pass context.TODO if you are unsure about which Context to use", report.Fixes(
				edit.Fix("Use context.TODO", edit.ReplaceWithNode(pass.Fset, call.Args[0], todo)),
				edit.Fix("Use context.Background", edit.ReplaceWithNode(pass.Fset, call.Args[0], bg))))
	}
	return nil, nil
}
