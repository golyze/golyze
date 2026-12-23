package linters

import (
	"cmp"
	"slices"
	"strings"

	wslv4 "github.com/bombsimon/wsl/v4"
	wslv5 "github.com/bombsimon/wsl/v5"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register(wslV4Linter())
	register(wslV5Linter())
}

// wsl (v4) is deprecated upstream in favor of wsl_v5. Both are one check:
// the analyzer reports cuddling and spacing problems as one stream, and
// wsl_v5 selects among its own checks with its enable and disable options.
func wslV4Linter() *Linter {
	conf := &wslv4.Configuration{
		StrictAppend:                     true,
		AllowAssignAndCallCuddle:         true,
		AllowMultiLineAssignCuddle:       true,
		AllowCuddleWithCalls:             []string{"Lock", "RLock"},
		AllowCuddleWithRHS:               []string{"Unlock", "RUnlock"},
		ErrorVariableNames:               []string{"err"},
		IncludeGenerated:                 true,
		ForceCaseTrailingWhitespaceLimit: 0,
	}
	a := wslv4.NewAnalyzer(conf)
	skipCgoFiles(a)
	inOrder(a)
	l := &Linter{Name: "wsl"}
	l.Checks = []*Check{{Name: "whitespace", Analyzer: a, Default: true, Doc: "Deprecated, use wsl_v5. Add or remove empty lines."}}
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("strict-append", &conf.StrictAppend),
			option("allow-assign-and-call", &conf.AllowAssignAndCallCuddle),
			option("allow-assign-and-anything", &conf.AllowAssignAndAnythingCuddle),
			option("allow-multiline-assign", &conf.AllowMultiLineAssignCuddle),
			option("force-case-trailing-whitespace", &conf.ForceCaseTrailingWhitespaceLimit),
			option("allow-trailing-comment", &conf.AllowTrailingComment),
			option("allow-separated-leading-comment", &conf.AllowSeparatedLeadingComment),
			option("allow-cuddle-declarations", &conf.AllowCuddleDeclaration),
			option("allow-cuddle-with-calls", &conf.AllowCuddleWithCalls),
			option("allow-cuddle-with-rhs", &conf.AllowCuddleWithRHS),
			option("allow-cuddle-used-in-block", &conf.AllowCuddleUsedInBlock),
			option("force-err-cuddling", &conf.ForceCuddleErrCheckAndAssign),
			option("error-variable-names", &conf.ErrorVariableNames),
			option("force-short-decl-cuddling", &conf.ForceExclusiveShortDeclarations),
		}
	})
	return l
}

func wslV5Linter() *Linter {
	conf := &wslv5.Configuration{
		IncludeGenerated:    true,
		AllowFirstInBlock:   true,
		BranchMaxLines:      2,
		CuddleMaxStatements: 1,
		Checks:              wslv5.DefaultChecks(),
	}
	a := wslv5.NewAnalyzer(conf)
	// golangci-lint renames the analyzer so its messages carry no prefix.
	a.Name = "wsl_v5"
	skipCgoFiles(a)
	l := &Linter{Name: "wsl_v5"}
	l.Checks = []*Check{{Name: "whitespace", Analyzer: a, Default: true, Doc: "Add or remove empty lines."}}
	preset := "default"
	var enable, disable []string
	l.Declare = sameOptions(l, func() []Option {
		return []Option{
			option("allow-first-in-block", &conf.AllowFirstInBlock),
			option("allow-whole-block", &conf.AllowWholeBlock),
			option("branch-max-lines", &conf.BranchMaxLines),
			option("case-max-lines", &conf.CaseMaxLines),
			option("cuddle-max-statements", &conf.CuddleMaxStatements),
			option("default", &preset),
			option("enable", &enable),
			option("disable", &disable),
		}
	})
	l.Apply = func() (err error) {
		conf.Checks, err = wslv5.NewCheckSet(preset, enable, disable)
		return err
	}
	return l
}

// inOrder makes the analyzer report by position. wsl keeps its findings in a
// map, and its order decides which one of a line is shown and fixed.
func inOrder(a *analysis.Analyzer) {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		var found []analysis.Diagnostic
		p := *pass
		p.Report = func(d analysis.Diagnostic) { found = append(found, d) }
		out, err := run(&p)
		slices.SortStableFunc(found, func(a, b analysis.Diagnostic) int { return cmp.Compare(a.Pos, b.Pos) })
		for _, d := range found {
			pass.Report(d)
		}
		return out, err
	}
}

// skipCgoFiles makes the analyzer ignore the files cgo generated. Run with
// golangci-lint, wsl never reports in a package's cgo files, because the
// unadjusted file name of cgo's output is not a .go file for it. golyze
// analyzes the same output, named *.cgo1.go, so it drops them to report the
// same.
func skipCgoFiles(a *analysis.Analyzer) {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		p := *pass
		p.Files = nil
		for _, f := range pass.Files {
			if !strings.HasSuffix(pass.Fset.PositionFor(f.Pos(), false).Filename, ".cgo1.go") {
				p.Files = append(p.Files, f)
			}
		}
		return run(&p)
	}
}
