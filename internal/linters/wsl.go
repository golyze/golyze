package linters

import (
	"go/ast"
	"go/token"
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
	keepComments(a)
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

// keepComments makes wsl_v5 remove only what follows the comments in the lines
// that it takes for blank. It overlooks that a comment on the line of a brace
// or a colon can go on below, and its fix would delete the rest with the */.
func keepComments(a *analysis.Analyzer) {
	run := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		reported := map[token.Pos]bool{}
		var moved []analysis.Diagnostic
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			was := d.Pos
			if !afterComments(pass, &d) {
				return
			}
			if d.Pos != was {
				moved = append(moved, d)
				return
			}
			reported[d.Pos] = true
			pass.Report(d)
		}
		res, err := run(&p)
		// wsl_v5 can have a finding of its own for the lines after the comment.
		for _, d := range moved {
			if !reported[d.Pos] {
				pass.Report(d)
			}
		}
		return res, err
	}
}

// afterComments moves the start of each edit that removes lines to the line
// after the last comment in them, and the finding along. It reports whether the
// finding still has an edit.
func afterComments(pass *analysis.Pass, d *analysis.Diagnostic) bool {
	i := slices.IndexFunc(pass.Files, func(f *ast.File) bool { return f.FileStart <= d.Pos && d.Pos <= f.FileEnd })
	if i < 0 {
		return true
	}
	comments, file := pass.Files[i].Comments, pass.Fset.File(d.Pos)
	line := func(p token.Pos) int { return file.PositionFor(p, false).Line }
	left := false
	for i := range d.SuggestedFixes {
		var edits []analysis.TextEdit
		for _, e := range d.SuggestedFixes[i].TextEdits {
			if len(e.NewText) == 0 {
				first := line(e.Pos)
				for _, group := range comments {
					for _, c := range group.List {
						if c.Pos() < e.End {
							// c.End() is short in a file with CRLF line ends.
							first = max(first, line(c.Pos())+strings.Count(c.Text, "\n")+1)
						}
					}
				}
				if first >= line(e.End) {
					continue
				}
				if first > line(e.Pos) {
					start := file.LineStart(first)
					if d.Pos == e.Pos {
						d.Pos = start
					}
					e.Pos = start
				}
			}
			edits = append(edits, e)
		}
		d.SuggestedFixes[i].TextEdits = edits
		left = left || len(edits) > 0
	}
	return left
}
