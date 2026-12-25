// Package rules has the rules of golyze's own code. Each stands for a mistake
// made here more than once.
package rules

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/golyze/golyze/hint"
)

// Analyzers are the rules. The ID of each is local/ and the analyzer's Name.
var Analyzers = []*analysis.Analyzer{
	AdjustedPosition,
	LinterInput,
	ModuleRoot,
	RawError,
}

// calls returns the Run of a rule that reports the calls that bad picks out.
func calls(message, instead string, bad func(pass *analysis.Pass, call *ast.CallExpr) bool) func(*analysis.Pass) (any, error) {
	return func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			ast.Inspect(file, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && bad(pass, call) {
					pass.Report(hint.Attach(analysis.Diagnostic{Pos: call.Pos(), End: call.End(), Message: message}, instead))
				}
				return true
			})
		}
		return nil, nil
	}
}

// callee returns the full name of the function that is called, such as
// (*net/http.Client).Do, or "".
func callee(pass *analysis.Pass, call *ast.CallExpr) string {
	if fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func); ok {
		return fn.FullName()
	}
	return ""
}
