package linters

import (
	"github.com/timakin/bodyclose/passes/bodyclose"
	"golang.org/x/tools/go/analysis"
)

func init() { register(bodycloseLinter()) }

func bodycloseLinter() *Linter {
	l := &Linter{Name: "bodyclose"}
	run := bodyclose.Analyzer.Run
	bodyclose.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		return run(onDisk(pass)) // it looks for //bodyclose:handled there
	}
	l.Checks = []*Check{{Name: "unclosed-body", Analyzer: bodyclose.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return boolFlagOptions(&bodyclose.Analyzer.Flags, map[string]string{"check-consumption": "check-consumption"})
	})
	return l
}
