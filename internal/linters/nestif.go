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
				if _, ok := cxGoFilePosition(pass, file); !ok {
					continue
				}
				f := pass.Fset.File(file.Pos())
				for _, is := range checker.Check(file, pass.Fset) {
					// is.Pos.Line follows //line directives, so it may name no
					// line of the file; the offset does not.
					line := f.PositionFor(f.Pos(is.Pos.Offset), false).Line
					pass.Report(analysis.Diagnostic{
						Pos:     f.LineStart(line),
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
