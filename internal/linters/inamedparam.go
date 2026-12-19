package linters

import "github.com/macabu/inamedparam"

func init() { register(inamedparamLinter()) }

func inamedparamLinter() *Linter {
	a := inamedparam.Analyzer
	l := &Linter{Name: "inamedparam"}
	l.Checks = []*Check{{Name: "unnamed-interface-param", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), a, o, map[string]string{"skip-single-param": "skip-single-param"})
		})
	}
	return l
}
