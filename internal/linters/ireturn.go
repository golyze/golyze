package linters

import (
	"github.com/butuzov/ireturn/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() { register(ireturnLinter()) }

func ireturnLinter() *Linter {
	flags := analyzer.NewAnalyzer().Flags
	// golangci-lint handles //nolint itself.
	if err := flags.Set("nonolint", "true"); err != nil {
		panic(err)
	}
	// An analyzer reads its flags once, on the first package.
	d := newDelegate("ireturn", nil, func() (*analysis.Analyzer, error) {
		a := analyzer.NewAnalyzer()
		a.Flags = flags
		return a, nil
	})
	l := &Linter{Name: "ireturn"}
	l.Checks = []*Check{{Name: "returns-interface", Analyzer: d.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{listFlagOption("allow", &flags, "allow"), listFlagOption("reject", &flags, "reject")}
	})
	l.Apply = d.rebuild
	return l
}
