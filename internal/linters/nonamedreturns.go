package linters

import "github.com/firefart/nonamedreturns/analyzer"

func init() { register(nonamedreturnsLinter()) }

func nonamedreturnsLinter() *Linter {
	a := analyzer.Analyzer
	l := &Linter{Name: "nonamedreturns"}
	l.Checks = []*Check{{Name: "named-return", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{
				"report-error-in-defer":      analyzer.FlagReportErrorInDefer,
				"allow-unused-named-returns": analyzer.FlagAllowUnusedNamedReturns,
			})
		})
	}
	return l
}
