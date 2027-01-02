package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

// CommentEnd is the rule local/commentend.
var CommentEnd = &analysis.Analyzer{
	Name: "commentend",
	Doc:  "report calls of End on a comment, which is too early in a file with \\r\\n",
	Run: calls(
		"End does not count the \\r in a comment over several lines, and is too early in a file with \\r\\n. Use suppress.CommentEnd or suppress.GroupEnd.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			name := callee(pass, call)
			return name == "(*go/ast.Comment).End" || name == "(*go/ast.CommentGroup).End"
		},
	),
}
