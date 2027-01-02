package rules

import (
	"go/ast"
	"go/constant"
	"regexp"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// LazyRegexp is the rule local/lazyregexp.
var LazyRegexp = &analysis.Analyzer{
	Name: "lazyregexp",
	Doc:  "report regular expressions that every run of golyze compiles, and invalid ones that none compiles",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, file := range pass.Files {
			for _, decl := range file.Decls {
				if _, ok := decl.(*ast.GenDecl); ok {
					ast.Inspect(decl, func(n ast.Node) bool { return compiledAtStart(pass, n) })
				}
			}
		}
		return invalidRegexp(pass)
	},
}

// compiledAtStart reports n when it compiles an expression in the declaration of a
// variable, and whether to look into it.
func compiledAtStart(pass *analysis.Pass, n ast.Node) bool {
	switch n := n.(type) {
	case *ast.FuncLit:
		return false
	case *ast.CallExpr:
		switch callee(pass, n) {
		case "regexp.MustCompile", "regexp.Compile", "regexp.MustCompilePOSIX", "regexp.CompilePOSIX":
			pass.ReportRangef(n, "Every run of golyze compiles this when it starts, needed or not. Use lazyregexp.New, which compiles it at the first Get.")
		}
	}
	return true
}

// invalidRegexp reports what regexp.MustCompile would have told at the start of any test.
var invalidRegexp = calls(
	"This is no valid regular expression: the first Get panics.",
	func(pass *analysis.Pass, call *ast.CallExpr) bool {
		if !strings.HasSuffix(callee(pass, call), "internal/lazyregexp.New") {
			return false
		}
		value := pass.TypesInfo.Types[call.Args[0]].Value
		if value == nil {
			return false
		}
		_, err := regexp.Compile(constant.StringVal(value))
		return err != nil
	},
)
