package linters

import "github.com/macabu/inamedparam"

func init() { register(inamedparamLinter()) }

func inamedparamLinter() *Linter {
	a := inamedparam.Analyzer
	l := &Linter{Name: "inamedparam"}
	l.Checks = []*Check{{Name: "unnamed-interface-param", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{FlagOption("skip-single-param", &a.Flags, "skip-single-param")}
	})
	return l
}
