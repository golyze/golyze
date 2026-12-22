package linters

import (
	"github.com/nakabonne/nestif"
	"golang.org/x/tools/go/analysis"
)

func init() { register(nestifLinter()) }

func nestifLinter() *Linter {
	minComplexity := 5
	a := &analysis.Analyzer{
		Name: "nestif",
		Doc:  "Reports deeply nested if statements",
		Run: func(pass *analysis.Pass) (any, error) {
			checker := &nestif.Checker{MinComplexity: minComplexity}
			for _, file := range pass.Files {
				position, ok := cxGoFilePosition(pass, file)
				if !ok {
					continue
				}
				nonAdj := pass.Fset.PositionFor(file.Pos(), false)
				f := pass.Fset.File(file.Pos())
				for _, is := range checker.Check(file, pass.Fset) {
					pass.Report(analysis.Diagnostic{
						Pos:     f.LineStart(is.Pos.Line + nonAdj.Line - position.Line),
						Message: is.Message,
					})
				}
			}
			return nil, nil
		},
	}
	l := &Linter{Name: "nestif"}
	l.Checks = []*Check{{Name: "nested-if", Analyzer: a, Default: true, Doc: "Report deeply nested if statements."}}
	l.Declare = sameOptions(l, func() []Option { return []Option{option("min-complexity", &minComplexity)} })
	return l
}
