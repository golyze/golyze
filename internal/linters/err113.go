package linters

import "github.com/Djarvur/go-err113"

func init() { register(err113Linter()) }

func err113Linter() *Linter {
	l := &Linter{Name: "err113"}
	l.Checks = []*Check{{Name: "dynamic-error", Analyzer: err113.NewAnalyzer(), Default: true}}
	return l
}
