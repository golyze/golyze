package linters

import "github.com/sashamelentyev/interfacebloat/pkg/analyzer"

func init() { register(interfacebloatLinter()) }

func interfacebloatLinter() *Linter {
	a := analyzer.New()
	l := &Linter{Name: "interfacebloat"}
	l.Checks = []*Check{{Name: "bloated-interface", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{"max": analyzer.InterfaceMaxMethodsFlag})
		})
	}
	return l
}
