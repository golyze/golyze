package linters

import (
	"fmt"
	"strings"

	"github.com/curioswitch/go-reassign"
)

func init() { register(reassignLinter()) }

func reassignLinter() *Linter {
	a := reassign.NewAnalyzer()
	l := &Linter{Name: "reassign"}
	l.Checks = []*Check{{Name: "reassigned-package-variable", Analyzer: a, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		return configureChecks(l, opts, func(c *Check, o map[string]any) error {
			var patterns []string
			if err := setOptions(c.ID(), o, map[string]any{"patterns": &patterns}); err != nil {
				return err
			}
			if len(patterns) == 0 {
				return nil
			}
			if err := a.Flags.Set(reassign.FlagPattern, fmt.Sprintf("^(%s)$", strings.Join(patterns, "|"))); err != nil {
				return fmt.Errorf("%s: option %q: %v", c.ID(), "patterns", err)
			}
			return nil
		})
	}
	return l
}
