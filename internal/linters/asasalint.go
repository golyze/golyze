package linters

import (
	"github.com/alingse/asasalint"
	"golang.org/x/tools/go/analysis"
)

func init() { register(asasalintLinter()) }

func asasalintLinter() *Linter {
	var exclude []string
	builtin := true
	d := newDelegate("asasalint", nil, func() (*analysis.Analyzer, error) {
		// Test files are left to exclusion rules, as golangci-lint does.
		return asasalint.NewAnalyzer(asasalint.LinterSetting{Exclude: exclude, NoBuiltinExclusions: !builtin})
	})
	l := &Linter{Name: "asasalint"}
	l.Checks = []*Check{{Name: "slice-as-variadic-any", Analyzer: d.Analyzer, Default: true}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{option("exclude", &exclude), option("use-builtin-exclusions", &builtin)}
	})
	l.Apply = d.rebuild
	return l
}
