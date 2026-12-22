package linters

import (
	"github.com/ultraware/funlen"
	"golang.org/x/tools/go/analysis"
)

func init() { register(funlenLinter()) }

func funlenLinter() *Linter {
	// A zero limit means these defaults too.
	lines, statements, ignoreComments := 60, 40, true
	a := &analysis.Analyzer{
		Name: "funlen",
		Doc:  "Checks for long functions.",
		Run: func(pass *analysis.Pass) (any, error) {
			return funlen.NewAnalyzer(lines, statements, ignoreComments).Run(pass)
		},
	}
	l := &Linter{Name: "funlen"}
	l.Checks = []*Check{{Name: "long-function", Analyzer: a, Default: true, Doc: "Report functions with too many lines or statements."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("lines", &lines), option("statements", &statements), option("ignore-comments", &ignoreComments)}
	})
	return l
}
