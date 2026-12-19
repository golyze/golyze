package linters

import "github.com/butuzov/ireturn/analyzer"

func init() { register(ireturnLinter()) }

func ireturnLinter() *Linter {
	a := analyzer.NewAnalyzer()
	// golangci-lint handles //nolint itself.
	mustSetFlag(a, "nonolint", "true")
	l := &Linter{Name: "ireturn"}
	l.Checks = []*Check{{Name: "returns-interface", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{"allow": "allow", "reject": "reject"})
		})
	}
	return l
}
