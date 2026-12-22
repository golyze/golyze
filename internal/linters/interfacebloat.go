package linters

import "github.com/sashamelentyev/interfacebloat/pkg/analyzer"

func init() { register(interfacebloatLinter()) }

func interfacebloatLinter() *Linter {
	a := analyzer.New()
	l := &Linter{Name: "interfacebloat"}
	l.Checks = []*Check{{Name: "bloated-interface", Analyzer: a, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{FlagOption("max", &a.Flags, analyzer.InterfaceMaxMethodsFlag)}
	})
	return l
}
