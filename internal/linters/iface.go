package linters

import (
	"github.com/uudashr/iface/identical"
	"github.com/uudashr/iface/opaque"
	"github.com/uudashr/iface/unexported"
	"github.com/uudashr/iface/unused"
	"github.com/uudashr/iface/unusedmethod"
	"golang.org/x/tools/go/analysis"
)

func init() { register(ifaceLinter()) }

// iface runs only `identical` unless the configuration enables more.
func ifaceLinter() *Linter {
	l := &Linter{Name: "iface"}
	for _, a := range []*analysis.Analyzer{identical.Analyzer, unused.Analyzer, opaque.Analyzer, unexported.Analyzer, unusedmethod.Analyzer} {
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Default: a == identical.Analyzer})
	}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setAnalyzerFlags(c.ID(), c.Analyzer, o, map[string]string{"nerd": "nerd", "exclude": "exclude"})
		})
	}
	return l
}
