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
	l.Configure = func(opts map[string]map[string]any) error {
		err := configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setOptions(c.ID(), o, map[string]any{"exclude": &exclude, "use-builtin-exclusions": &builtin})
		})
		if err != nil {
			return err
		}
		return d.rebuild()
	}
	return l
}
