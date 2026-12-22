package linters

import (
	"reflect"

	"golang.org/x/tools/go/analysis"
)

// splitBase wraps an upstream analyzer that reports for several checks in one
// pass. It returns the diagnostics as its result instead of reporting them,
// and splitView analyzers hand each check its own.
func splitBase(a *analysis.Analyzer) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:             a.Name + "_all",
		Doc:              a.Doc,
		Requires:         a.Requires,
		RunDespiteErrors: a.RunDespiteErrors,
		ResultType:       reflect.TypeFor[[]analysis.Diagnostic](),
		Run: func(pass *analysis.Pass) (any, error) {
			var out []analysis.Diagnostic
			p := *pass
			p.Analyzer = a
			p.Report = func(d analysis.Diagnostic) { out = append(out, d) }
			if _, err := a.Run(&p); err != nil {
				return nil, err
			}
			return out, nil
		},
	}
}

// splitView reports the diagnostics of base that keep accepts.
func splitView(base *analysis.Analyzer, name, doc string, keep func(analysis.Diagnostic) bool) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name:     name,
		Doc:      doc,
		Requires: []*analysis.Analyzer{base},
		Run: func(pass *analysis.Pass) (any, error) {
			for _, d := range pass.ResultOf[base].([]analysis.Diagnostic) {
				if keep(d) {
					pass.Report(d)
				}
			}
			return nil, nil
		},
	}
}

// identityMessage is the Linter.Message of linters whose analyzers are split
// views: golangci-lint prints the upstream message as it is.
func identityMessage(_ *Check, msg string) string { return msg }
