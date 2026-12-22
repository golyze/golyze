package linters

import "github.com/firefart/nonamedreturns/analyzer"

func init() { register(nonamedreturnsLinter()) }

func nonamedreturnsLinter() *Linter {
	a := analyzer.Analyzer
	l := &Linter{Name: "nonamedreturns"}
	l.Checks = []*Check{{Name: "named-return", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return flagOptions(&a.Flags, map[string]string{
			"report-error-in-defer":      analyzer.FlagReportErrorInDefer,
			"allow-unused-named-returns": analyzer.FlagAllowUnusedNamedReturns,
		})
	})
	return l
}
