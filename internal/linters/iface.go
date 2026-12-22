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
		readsComments("iface", a)
		l.Checks = append(l.Checks, &Check{Name: a.Name, Analyzer: a, Default: a == identical.Analyzer})
	}
	l.Declare = func() map[string][]Option {
		out := map[string][]Option{}
		for _, c := range l.Checks {
			flags := &c.Analyzer.Flags
			out[c.Name] = []Option{FlagOption("nerd", flags, "nerd")}
			if flags.Lookup("exclude") != nil {
				out[c.Name] = append(out[c.Name], listFlagOption("exclude", flags, "exclude"))
			}
		}
		return out
	}
	return l
}
