package rules

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// GlobDir is the rule local/globdir.
var GlobDir = &analysis.Analyzer{
	Name: "globdir",
	Doc:  "report filepath.Glob below a directory whose name can hold a [",
	Run: calls(
		"filepath.Glob reads a [ or * in the name of a directory as part of the pattern, and then finds nothing. Use fs.Glob(os.DirFS(dir), pattern).",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			return callee(pass, call) == "path/filepath.Glob" && !literalDirs(pass, call.Args[0])
		},
	),
}

// literalDirs says whether the directories of a pattern are names that the author
// chose, or went through globQuote.
func literalDirs(pass *analysis.Pass, pattern ast.Expr) bool {
	pattern = ast.Unparen(pattern)
	if pass.TypesInfo.Types[pattern].Value != nil {
		return true
	}
	switch e := pattern.(type) {
	case *ast.Ident:
		return packageVar(pass, e)
	case *ast.SelectorExpr:
		return packageVar(pass, e.Sel)
	case *ast.CallExpr:
		name := callee(pass, e)
		if strings.HasSuffix(name, ".globQuote") {
			return true
		}
		if name != "path/filepath.Join" || len(e.Args) == 0 || e.Ellipsis.IsValid() {
			return false
		}
		// The last element is the pattern, whatever it is.
		for _, dir := range e.Args[:len(e.Args)-1] {
			if !literalDirs(pass, dir) {
				return false
			}
		}
		return len(e.Args) > 1
	}
	return false
}

func packageVar(pass *analysis.Pass, name *ast.Ident) bool {
	v, ok := pass.TypesInfo.Uses[name].(*types.Var)
	return ok && v.Pkg() != nil && v.Parent() == v.Pkg().Scope()
}
