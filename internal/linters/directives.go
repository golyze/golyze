package linters

import (
	"go/ast"
	"strings"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/facts/directives"
	"honnef.co/go/tools/analysis/lint"
)

// staticcheck's directives analyzer builds an ast.CommentMap for every file
// to find `//lint:` comments; on opentelemetry-go's generated files that
// took longer than all of staticcheck's checks together. Files without such
// a comment contribute nothing, so only the others are passed on.
func init() {
	directives.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		// Only unused looks at the result, for U1000.
		if disregarded["unused"] {
			return []lint.Directive(nil), nil
		}
		var files []*ast.File
		for _, f := range pass.Files {
			if hasLintDirective(f) {
				files = append(files, f)
			}
		}
		return lint.ParseDirectives(files, pass.Fset), nil
	}
}

func hasLintDirective(f *ast.File) bool {
	for _, cg := range f.Comments {
		for _, c := range cg.List {
			if strings.HasPrefix(c.Text, "//lint:") {
				return true
			}
		}
	}
	return false
}
