package linters

import "github.com/gostaticanalysis/nilerr"

func init() { register(nilerrLinter()) }

func nilerrLinter() *Linter {
	readsComments("nilerr", nilerr.Analyzer)
	l := &Linter{Name: "nilerr"}
	l.Checks = []*Check{{Name: "nil-error-return", Analyzer: nilerr.Analyzer, Default: true}}
	return l
}
