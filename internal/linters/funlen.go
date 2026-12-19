package linters

import (
	"github.com/ultraware/funlen"
	"golang.org/x/tools/go/analysis"
)

func init() { register(funlenLinter()) }

func funlenLinter() *Linter {
	// A zero limit means funlen's own default (60 lines, 40 statements).
	lines, statements, ignoreComments := 0, 0, true
	a := &analysis.Analyzer{
		Name: "funlen",
		Doc:  "Checks for long functions.",
		Run: func(pass *analysis.Pass) (any, error) {
			return funlen.NewAnalyzer(lines, statements, ignoreComments).Run(pass)
		},
	}
	l := &Linter{Name: "funlen"}
	l.Checks = []*Check{{Name: "long-function", Analyzer: a, Default: true, Doc: "Report functions with too many lines or statements."}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			err := setOptions("funlen/"+name, o, map[string]any{"lines": &lines, "statements": &statements, "ignore-comments": &ignoreComments})
			if err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
