package linters

import "github.com/charithe/durationcheck"

func init() { register(durationcheckLinter()) }

func durationcheckLinter() *Linter {
	l := &Linter{Name: "durationcheck"}
	l.Checks = []*Check{{Name: "duration-multiplication", Analyzer: durationcheck.Analyzer, Default: true}}
	return l
}
