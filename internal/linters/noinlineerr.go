package linters

import "github.com/AlwxSin/noinlineerr"

func init() { register(noinlineerrLinter()) }

func noinlineerrLinter() *Linter {
	l := &Linter{Name: "noinlineerr"}
	l.Checks = []*Check{{Name: "inline-error", Analyzer: noinlineerr.NewAnalyzer(), Default: true}}
	return l
}
