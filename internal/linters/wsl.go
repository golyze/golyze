package linters

import (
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
	l := &Linter{Name: "wsl"}
	l.Checks = []*Check{{Name: "whitespace", Analyzer: a, Default: true, Doc: "Add or remove empty lines."}}
	l.Configure = func(opts map[string]map[string]any) error {
		return textCheckOptions(l, opts, map[string]map[string]any{"whitespace": {
			"strict-append":                   &conf.StrictAppend,
			"allow-assign-and-call":           &conf.AllowAssignAndCallCuddle,
			"allow-assign-and-anything":       &conf.AllowAssignAndAnythingCuddle,
			"allow-multiline-assign":          &conf.AllowMultiLineAssignCuddle,
			"force-case-trailing-whitespace":  &conf.ForceCaseTrailingWhitespaceLimit,
			"allow-trailing-comment":          &conf.AllowTrailingComment,
			"allow-separated-leading-comment": &conf.AllowSeparatedLeadingComment,
			"allow-cuddle-declarations":       &conf.AllowCuddleDeclaration,
			"allow-cuddle-with-calls":         &conf.AllowCuddleWithCalls,
			"allow-cuddle-with-rhs":           &conf.AllowCuddleWithRHS,
			"allow-cuddle-used-in-block":      &conf.AllowCuddleUsedInBlock,
			"force-err-cuddling":              &conf.ForceCuddleErrCheckAndAssign,
			"error-variable-names":            &conf.ErrorVariableNames,
			"force-short-decl-cuddling":       &conf.ForceExclusiveShortDeclarations,
		}})
	}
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
	l.Configure = func(opts map[string]map[string]any) error {
		var preset string
		var enable, disable []string
		err := textCheckOptions(l, opts, map[string]map[string]any{"whitespace": {
			"allow-first-in-block":  &conf.AllowFirstInBlock,
			"allow-whole-block":     &conf.AllowWholeBlock,
			"branch-max-lines":      &conf.BranchMaxLines,
			"case-max-lines":        &conf.CaseMaxLines,
			"cuddle-max-statements": &conf.CuddleMaxStatements,
			"default":               &preset,
			"enable":                &enable,
			"disable":               &disable,
		}})
		if err != nil {
			return err
		}
		if o, ok := opts["whitespace"]; ok && (o["default"] != nil || o["enable"] != nil || o["disable"] != nil) {
			conf.Checks, err = wslv5.NewCheckSet(preset, enable, disable)
		}
		return err
	}
	return l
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
