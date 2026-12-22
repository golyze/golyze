package linters

import (
	"github.com/timakin/bodyclose/passes/bodyclose"
)

func init() { register(bodycloseLinter()) }

func bodycloseLinter() *Linter {
	l := &Linter{Name: "bodyclose"}
	l.Checks = []*Check{{Name: "unclosed-body", Analyzer: bodyclose.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return boolFlagOptions(&bodyclose.Analyzer.Flags, map[string]string{"check-consumption": "check-consumption"})
	})
	return l
}
