package linters

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	exhaustruct4 "dev.gaijin.team/go/exhaustruct/v4/analyzer"
	exhaustruct5 "dev.gaijin.team/go/exhaustruct/v5/analyzer"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/suppress"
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
	var asWritten analyze
	d := newDelegate("exhaustruct_v5", nil, func() (*analysis.Analyzer, error) {
		a, err := exhaustruct5.NewAnalyzerWithConfig(cfg)
		if err == nil {
			a.Run = withMistakesOfHidden(a.Run, &asWritten)
		}
		return a, err
	})
	// The analyzer of the directives is the only one that reads them. It is in an
	// internal package, and every build of the analyzer requires the same one.
	reads := slices.IndexFunc(d.Requires, func(a *analysis.Analyzer) bool { return a.Name == "exhaustructdirectives" })
	asWritten = d.Requires[reads].Run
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

type analyze = func(*analysis.Pass) (any, error)

// withMistakesOfHidden makes run report the mistakes in the directives that are
// not honored too. A comment with no name but ignore is hidden whole, since
// every other text in its place is honored or a mistake of its own, so those
// come from reading the comments as written.
func withMistakesOfHidden(run analyze, asWritten *analyze) analyze {
	return func(pass *analysis.Pass) (any, error) {
		if honorsComments {
			return run(pass)
		}
		type mistake struct {
			pos     token.Pos
			message string
		}
		var held []analysis.Diagnostic
		reported := map[mistake]bool{}
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			held = append(held, d)
			reported[mistake{d.Pos, d.Message}] = true
		}
		res, err := run(&p)
		if err != nil {
			return nil, err
		}
		for _, f := range pass.Files {
			hidden := map[token.Pos]bool{}
			for group, without := range suppress.Without(f, "exhaustruct_v5") {
				for i, c := range group.List {
					hidden[c.Slash] = c.Text != without.List[i].Text
				}
			}
			if len(hidden) == 0 {
				continue
			}
			index, err := (*asWritten)(&analysis.Pass{Fset: pass.Fset, Files: []*ast.File{f}, TypesInfo: &types.Info{}})
			if err != nil {
				return nil, err
			}
			for _, d := range index.(interface{ Diagnostics() []analysis.Diagnostic }).Diagnostics() {
				// The others say that a directive displaces another, which a
				// hidden one does not.
				aboutOthers := strings.Contains(d.Message, "conflicting directive") || strings.Contains(d.Message, "multiple exhaustruct directives")
				if hidden[d.Pos] && !aboutOthers && !reported[mistake{d.Pos, d.Message}] {
					pass.Report(d)
				}
			}
		}
		// Last, since a line keeps the first of its findings, and upstream
		// reports the directives before the literals.
		for _, d := range held {
			pass.Report(d)
		}
		return res, nil
	}
}
