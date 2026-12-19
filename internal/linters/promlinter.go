package linters

import (
	"fmt"

	"github.com/yeya24/promlinter"
	"golang.org/x/tools/go/analysis"
)

func init() { register(promlinterLinter()) }

var promlinterSettings promlinter.Setting

var promlinterAnalyzer = &analysis.Analyzer{
	Name: "promlinter",
	Doc:  "Check Prometheus metrics naming via promlint",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, i := range promlinter.RunLint(pass.Fset, pass.Files, promlinterSettings) {
			pass.Report(analysis.Diagnostic{
				Pos:     position(pass, i.Pos.Filename, i.Pos.Offset),
				Message: fmt.Sprintf("Metric: %s Error: %s", i.Metric, i.Text),
			})
		}
		return nil, nil
	},
}

func promlinterLinter() *Linter {
	l := &Linter{Name: "promlinter", Reporter: true}
	l.Checks = []*Check{{
		Name: "metric-naming", Analyzer: promlinterAnalyzer, Default: true,
		Doc: "Check Prometheus metric names with promlint.",
	}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			if err := setOptions("promlinter/"+name, o, map[string]any{
				"strict": &promlinterSettings.Strict, "disabled-linters": &promlinterSettings.DisabledLintFuncs,
			}); err != nil {
				return err
			}
		}
		return nil
	}
	return l
}
