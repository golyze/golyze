package linters

import "github.com/sonatard/noctx"

func init() { register(noctxLinter()) }

func noctxLinter() *Linter {
	l := &Linter{Name: "noctx"}
	l.Checks = []*Check{{Name: "missing-context", Analyzer: noctx.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option { return []Option{ignoreFunctions} })
	return l
}
