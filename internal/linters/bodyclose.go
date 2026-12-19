package linters

import (
	"github.com/timakin/bodyclose/passes/bodyclose"
)

func init() { register(bodycloseLinter()) }

func bodycloseLinter() *Linter {
	l := &Linter{Name: "bodyclose"}
	l.Checks = []*Check{{Name: "unclosed-body", Analyzer: bodyclose.Analyzer, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		for name, o := range opts {
			var consumption bool
			if err := setOptions("bodyclose/"+name, o, map[string]any{"check-consumption": &consumption}); err != nil {
				return err
			}
			if _, ok := o["check-consumption"]; ok {
				if err := bodyclose.Analyzer.Flags.Set("check-consumption", flagValue(consumption)); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return l
}
