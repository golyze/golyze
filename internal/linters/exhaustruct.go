package linters

import (
	"slices"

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
	readsComments("exhaustruct", d.Analyzer)
	l := &Linter{Name: "exhaustruct"}
	l.Checks = []*Check{{Name: "missing-struct-fields", Analyzer: d.Analyzer, Default: true, Doc: "Deprecated, use exhaustruct_v5. Report struct literals that leave fields uninitialized."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("include", &cfg.IncludeRx),
			option("exclude", &cfg.ExcludeRx),
			option("allow-empty", &cfg.AllowEmpty),
			option("allow-empty-rx", &cfg.AllowEmptyRx),
			option("allow-empty-returns", &cfg.AllowEmptyReturns),
			option("allow-empty-declarations", &cfg.AllowEmptyDeclarations),
		}
	})
	l.Apply = d.rebuild
	return l
}

func exhaustructV5Linter() *Linter {
	var cfg exhaustruct5.Config
	d := newDelegate("exhaustruct_v5", nil, func() (*analysis.Analyzer, error) {
		return exhaustruct5.NewAnalyzerWithConfig(cfg)
	})
	// The analyzer of the directives is the only one that reads them. It is in an
	// internal package, and every build of the analyzer requires the same one.
	reads := slices.IndexFunc(d.Requires, func(a *analysis.Analyzer) bool { return a.Name == "exhaustructdirectives" })
	readsComments("exhaustruct_v5", d.Requires[reads])
	l := &Linter{Name: "exhaustruct_v5"}
	l.Checks = []*Check{{Name: "missing-struct-fields", Analyzer: d.Analyzer, Default: true, Doc: "Report struct literals that leave fields uninitialized."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("enforce-patterns", (*[]string)(&cfg.EnforcePatterns)),
			option("ignore-patterns", (*[]string)(&cfg.IgnorePatterns)),
			option("optional-patterns", (*[]string)(&cfg.OptionalPatterns)),
			option("allow-empty", &cfg.AllowEmpty),
			option("allow-empty-patterns", (*[]string)(&cfg.AllowEmptyPatterns)),
			option("allow-empty-returns", &cfg.AllowEmptyReturns),
			option("allow-empty-declarations", &cfg.AllowEmptyDeclarations),
			option("allow-empty-blank-assignments", &cfg.AllowEmptyBlankAssignments),
			option("explicit-mode", &cfg.ExplicitMode),
		}
	})
	l.Apply = d.rebuild
	return l
}
