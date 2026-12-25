package rules

import (
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
)

// RawError is the rule local/rawerror.
var RawError = &analysis.Analyzer{
	Name: "rawerror",
	Doc:  "report errors that are printed as they are",
	Run: calls(
		"An error printed as it is can forge golyze's output, with a line break or an escape sequence in it. Use printError.",
		"Inside a longer line, pass err.Error() through printableLines.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			switch callee(pass, call) {
			case "fmt.Fprint", "fmt.Fprintf", "fmt.Fprintln":
				return slices.ContainsFunc(call.Args, func(arg ast.Expr) bool { return isError(pass.TypesInfo.TypeOf(arg)) })
			}
			return false
		},
	),
}

var errorType = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

func isError(t types.Type) bool {
	basic, ok := t.(*types.Basic)
	return t != nil && (!ok || basic.Kind() != types.UntypedNil) && types.Implements(t, errorType)
}
