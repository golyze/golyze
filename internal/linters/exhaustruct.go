package linters

import (
	"fmt"

	exhaustruct4 "dev.gaijin.team/go/exhaustruct/v4/analyzer"
	exhaustruct5 "dev.gaijin.team/go/exhaustruct/v5/analyzer"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register(exhaustructLinter())
	register(exhaustructV5Linter())
}

// exhaustruct is the deprecated v4 analyzer under golangci-lint's name
// "exhaustruct"; exhaustruct_v5 is its replacement, with its own options.
func exhaustructLinter() *Linter {
	var cfg exhaustruct4.Config
	d := newDelegate("exhaustruct", nil, func() (*analysis.Analyzer, error) {
		return exhaustruct4.NewAnalyzer(cfg)
	})
	l := &Linter{Name: "exhaustruct"}
	l.Checks = []*Check{{Name: "missing-struct-fields", Analyzer: d.Analyzer, Default: true, Doc: "Report struct literals that leave fields uninitialized."}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setOptions(c.ID(), o, map[string]any{
				"include":                  &cfg.IncludeRx,
				"exclude":                  &cfg.ExcludeRx,
				"allow-empty":              &cfg.AllowEmpty,
				"allow-empty-rx":           &cfg.AllowEmptyRx,
				"allow-empty-returns":      &cfg.AllowEmptyReturns,
				"allow-empty-declarations": &cfg.AllowEmptyDeclarations,
			})
		})
		if err != nil {
			return err
		}
		if err := d.rebuild(); err != nil {
			return fmt.Errorf("exhaustruct: %v", err)
		}
		return nil
	}
	return l
}

func exhaustructV5Linter() *Linter {
	var cfg exhaustruct5.Config
	d := newDelegate("exhaustruct_v5", nil, func() (*analysis.Analyzer, error) {
		return exhaustruct5.NewAnalyzerWithConfig(cfg)
	})
	l := &Linter{Name: "exhaustruct_v5"}
	l.Checks = []*Check{{Name: "missing-struct-fields", Analyzer: d.Analyzer, Default: true, Doc: "Report struct literals that leave fields uninitialized."}}
	l.Configure = func(opts map[string]map[string]any) error {
		err := configureChecks(l, opts, func(c *Check, o map[string]any) error {
			return setOptions(c.ID(), o, map[string]any{
				"enforce-patterns":              &cfg.EnforcePatterns,
				"ignore-patterns":               &cfg.IgnorePatterns,
				"optional-patterns":             &cfg.OptionalPatterns,
				"allow-empty":                   &cfg.AllowEmpty,
				"allow-empty-patterns":          &cfg.AllowEmptyPatterns,
				"allow-empty-returns":           &cfg.AllowEmptyReturns,
				"allow-empty-declarations":      &cfg.AllowEmptyDeclarations,
				"allow-empty-blank-assignments": &cfg.AllowEmptyBlankAssignments,
				"explicit-mode":                 &cfg.ExplicitMode,
			})
		})
		if err != nil {
			return err
		}
		if err := d.rebuild(); err != nil {
			return fmt.Errorf("exhaustruct_v5: %v", err)
		}
		return nil
	}
	return l
}
