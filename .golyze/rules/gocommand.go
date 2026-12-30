package rules

import (
	"go/ast"
	"go/constant"

	"golang.org/x/tools/go/analysis"
)

// GoCommand is the rule local/gocommand.
var GoCommand = &analysis.Analyzer{
	Name: "gocommand",
	Doc:  "report go commands that golyze runs on its own",
	Run: calls(
		"An error of this command can lack what go says of it, such as that there is no go.mod. Use package gocmd. When it needs a process group or the like, write //golyze:ignore local/gocommand and why.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			name := 0
			switch callee(pass, call) {
			case "os/exec.Command":
			case "os/exec.CommandContext":
				name = 1
			default:
				return false
			}
			value := pass.TypesInfo.Types[call.Args[name]].Value
			return value != nil && constant.StringVal(value) == "go"
		},
	),
}
