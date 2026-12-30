package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// TempDir is the rule local/tempdir.
var TempDir = &analysis.Analyzer{
	Name: "tempdir",
	Doc:  "report temporary files that stay when a signal ends golyze",
	Run: calls(
		"What this makes stays when Ctrl-C ends golyze: a signal runs no defer. Use tempdir.Make or tempdir.MakeIn. When something else removes it, write //golyze:ignore local/tempdir and what that is.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			switch callee(pass, call) {
			case "os.MkdirTemp", "os.CreateTemp":
				return true
			}
			return false
		},
	),
}
