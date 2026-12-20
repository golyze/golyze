package linters

import (
	"fmt"

	"github.com/raeperd/recvcheck"
	"golang.org/x/tools/go/analysis"
)

func init() { register(recvcheckLinter()) }

func recvcheckLinter() *Linter {
	var cfg recvcheck.Settings
	d := newDelegate("recvcheck", nil, func() (*analysis.Analyzer, error) {
		return recvcheck.NewAnalyzer(cfg), nil
	})
	l := &Linter{Name: "recvcheck"}
	l.Checks = []*Check{{Name: "mixed-receivers", Analyzer: d.Analyzer, Default: true}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setOptions(c.ID(), o, map[string]any{
				"disable-builtin": &cfg.DisableBuiltin,
				"exclusions":      &cfg.Exclusions,
			})
		})
		if err != nil {
			return err
		}
		if err := d.rebuild(); err != nil {
			return fmt.Errorf("recvcheck: %w", err)
		}
		return nil
	}
	return l
}
