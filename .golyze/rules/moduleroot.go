package rules

import (
	"go/ast"
	"go/constant"

	"golang.org/x/tools/go/analysis"
)

// ModuleRoot is the rule local/moduleroot.
var ModuleRoot = &analysis.Analyzer{
	Name: "moduleroot",
	Doc:  "report code that takes any go.mod for a module",
	Run: calls(
		"A go.mod that is there does not make a module, since a directory can have that name. Use load.IsModuleRoot, or load.ModuleRoot for the module that a directory is in.",
		"To read the file, call os.ReadFile, which fails on a directory.",
		func(pass *analysis.Pass, call *ast.CallExpr) bool {
			if name := callee(pass, call); name != "os.Stat" && name != "os.Lstat" {
				return false
			}
			join, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
			if !ok || callee(pass, join) != "path/filepath.Join" || len(join.Args) == 0 {
				return false
			}
			last := pass.TypesInfo.Types[join.Args[len(join.Args)-1]].Value
			return last != nil && last.Kind() == constant.String && constant.StringVal(last) == "go.mod"
		},
	),
}
