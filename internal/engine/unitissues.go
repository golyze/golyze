package engine

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/scanner"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

func missingTypeIssues(u *check.Unit, pl *placer) []report.Issue {
	var out []report.Issue
	for _, m := range u.MissingTypes {
		out = append(out, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: m.Msg, Pos: pl.reported(m.Pos), CgoFailed: u.LostToCgo})
	}
	return out
}

// skippedIssues returns the reasons why u does not compile, or was not
// analyzed, that are reported although the filters left them out of shown: every
// syntax error, since type errors elsewhere often only follow from one, and one
// of the other reasons, the first outside the files golyze reports nothing in, or
// else the first of all. A package that has only ignored files gets none.
func (s *scope) skippedIssues(u *check.Unit, syntax, reasons, shown []report.Issue, proc *report.Processor) []report.Issue {
	c := s.files[u.Pkg]
	for _, is := range slices.Concat(syntax, reasons) {
		s.of(is.Pos.Filename, u.Pkg) // notes a file of another package
	}
	if !slices.ContainsFunc(u.Pkg.Sources, func(name string) bool { return !c.Ignored(name) }) {
		return nil
	}
	out := slices.DeleteFunc(syntax, func(is report.Issue) bool {
		return slices.ContainsFunc(shown, func(o report.Issue) bool { return o.Rule == syntaxRule && o.Pos == is.Pos })
	})
	if len(reasons) > 0 {
		report.Sort(reasons)
		i := slices.IndexFunc(reasons, func(is report.Issue) bool {
			return !c.Ignored(is.Pos.Filename) && !proc.IsGenerated(is.Pos.Filename)
		})
		out = append(out, reasons[max(i, 0)])
	}
	return out
}

// unexplained returns a finding for a run that did not analyze files and has no
// finding that says why, which would otherwise pass. Each cause is meant to have a
// better one of its own, at its place in the code, so this one shows a bug of golyze.
func unexplained(issues []report.Issue, unanalyzed []string) []report.Issue {
	if len(unanalyzed) == 0 || slices.ContainsFunc(issues, func(is report.Issue) bool { return is.Linter == "typecheck" }) {
		return nil
	}
	return []report.Issue{{
		Rule: typecheckRule, Linter: "typecheck", Level: "error",
		Text: "this package was not analyzed because of an error that golyze does not show, which is a bug in golyze; go vet can show the error, and https://github.com/golyze/golyze/issues takes the report",
		Pos:  token.Position{Filename: unanalyzed[0], Line: 1, Column: 1},
	}}
}

// syntaxAlone leaves the first syntax error on a line that has one, and nothing
// else: the type errors there often only follow from it.
func syntaxAlone(issues []report.Issue) []report.Issue {
	first := map[sourceLine]report.Issue{}
	for _, is := range issues {
		if is.Rule != syntaxRule {
			continue
		}
		at := lineOf(is.Pos)
		if old, ok := first[at]; !ok || cmp.Or(cmp.Compare(is.Pos.Column, old.Pos.Column), cmp.Compare(is.Text, old.Text)) < 0 {
			first[at] = is
		}
	}
	if len(first) == 0 {
		return issues
	}
	return slices.DeleteFunc(issues, func(is report.Issue) bool {
		syntax, ok := first[lineOf(is.Pos)]
		return ok && is != syntax
	})
}

// compileIssues are the syntax and type errors of u, and what else go refuses
// it for.
func compileIssues(u *check.Unit, pl *placer) []report.Issue {
	var issues []report.Issue
	typed := map[sourceLine]bool{}
	for _, e := range u.TypeErrors {
		typed[lineOf(pl.reported(e.Pos))] = true
	}
	for _, e := range u.ParseErrors {
		issues = append(issues, report.Issue{Rule: syntaxRule, Linter: "typecheck", Level: "error", Text: syntaxText(e), Pos: syntaxPosition(e)})
		// The text above only counts the later errors of a file, so one is
		// listed where a type error would be all that its line shows.
		var list scanner.ErrorList
		if !errors.As(e, &list) {
			continue
		}
		for _, later := range list[min(1, len(list)):] {
			if typed[lineOf(later.Pos)] {
				issues = append(issues, report.Issue{Rule: syntaxRule, Linter: "typecheck", Level: "error", Text: later.Msg, Pos: later.Pos})
			}
		}
	}
	type typeError struct {
		report.Issue
		parts []string // what go/types says of other places
	}
	var errs []*typeError
	var of *typeError // the last one, or nil when it is not shown
	var last report.Issue
	undownloaded := undownloadedAt(u)
	for _, e := range u.TypeErrors {
		is := report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: e.Msg, Pos: pl.reported(e.Pos), CgoFailed: u.LostToCgo, Undownloaded: undownloaded[e.Pos]}
		sameLine := lineOf(is.Pos) == lineOf(last.Pos)
		if more, ok := strings.CutPrefix(e.Msg, "\t"); ok { // go/types goes on from the error before
			if of != nil && !sameLine {
				of.parts = append(of.parts, fmt.Sprintf("%s at %s:%d", more, nearName(is.Pos.Filename, last.Pos.Filename), is.Pos.Line))
			}
			continue
		}
		// The go command too prints a message once that a line has twice in a row.
		if of = nil; !sameLine || is.Text != last.Text {
			is.Undefined = strings.Join(u.Undefined(e), "\x00")
			of = &typeError{Issue: is}
			errs = append(errs, of)
		}
		last = is
	}
	for _, e := range errs {
		if len(e.parts) > 0 {
			e.Text += " (" + strings.Join(e.parts, ", ") + ")"
		}
		issues = append(issues, e.Issue)
	}
	for _, e := range u.GoErrors {
		issues = append(issues, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: e.Msg, Pos: pl.reported(e.Pos)})
	}
	for _, e := range u.BrokenImports {
		issues = append(issues, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: e.Msg, Pos: pl.reported(e.Pos), ReportedIn: e.ReportedIn, Undownloaded: undownloaded[e.Pos]})
	}
	return syntaxAlone(issues)
}

// undownloadedAt returns the modules that go could not download, by the places where check
// puts the error of an import that needs one.
func undownloadedAt(u *check.Unit) map[token.Pos]string {
	if len(u.TypeErrors)+len(u.BrokenImports) == 0 {
		return nil
	}
	var out map[token.Pos]string
	for _, f := range u.Files {
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			if m := u.Pkg.Stated(path).Undownloaded; m != "" {
				if out == nil {
					out = map[token.Pos]string{}
				}
				out[spec.Pos()], out[spec.Path.Pos()] = m, m
			}
		}
	}
	return out
}

// nearName is a short name for a file in a message about a place in from. It has
// only the directory of a file of another package, whose path is one of the
// machine that built golyze in the standard library that the binary carries.
func nearName(name, from string) string {
	if dir := filepath.Dir(name); dir != filepath.Dir(from) {
		return filepath.Base(dir) + "/" + filepath.Base(name)
	}
	return filepath.Base(name)
}

// unitIssues turns one linted package's errors and diagnostics into issues
// at their configured levels, with the findings about its suppression
// comments. A Go rule's diagnostic at warning or error that golyze cannot show
// is an error instead, one for each rule: dropped, it would make the code look
// clean. At shadow it is an Unshown, also one for each rule.
func (s *scope) unitIssues(u *check.Unit, fset *token.FileSet, diags []driver.Diagnostic, sup *suppressions, again *reruns, generated func(file string) bool) ([]report.Issue, []error, []Unshown) {
	unshown, atShadow := map[string]string{}, map[string]string{}
	issues := append(sup.findings(), compileIssues(u, sup.placer)...)
	lits := newLiterals(u, fset)
	for _, d := range diags {
		// A built-in check and a Go rule can have the same analyzer.
		for _, chk := range linters.ChecksOf(d.Analyzer) {
			how := asReported
			if chk.Linter.PhysicalPos {
				how = asPhysical
			}
			loc, ok := sup.place(d.Pos, d.End, how)
			if !ok {
				continue
			}
			pos := loc.Pos
			if !again.applies(u.Pkg, chk, d, pos.Filename, fset.PositionFor(d.Pos, false).Filename) {
				continue
			}
			// Another configuration can turn chk on, or mean another rule by its ID.
			c := s.of(pos.Filename, u.Pkg)
			if !s.on(c, chk) || s.retired[u.Pkg][chk] {
				continue
			}
			// A Go rule can report in a file that golyze shows nothing of, and
			// its finding must not get lost without a word.
			if chk.Linter.Name == "local" && !report.ShowsIn(pos.Filename) {
				// Without a position, the files of the package say whether the
				// rule's findings are wanted.
				files, at := []string{pos.Filename}, fmt.Sprintf("at %s, which is not in a Go file", pos)
				if pos.Filename == "" {
					files, at = u.Pkg.Sources, "without a position"
				}
				level := config.Off
				for _, name := range files {
					if !c.Ignored(name) && !generated(name) {
						level = max(level, c.LevelFor(chk.ID(), name))
					}
				}
				if level > config.Off {
					texts := unshown
					if level < config.Warning {
						texts = atShadow
					}
					text := fmt.Sprintf("%s: %s: cannot show a finding %s (the rule has to report it in a Go file): %q", u.Pkg.PkgPath, chk.ID(), at, d.Message)
					// The least, since an analyzer can report in the order of a map.
					if old, ok := texts[chk.ID()]; !ok || text < old {
						texts[chk.ID()] = text
					}
				}
				continue
			}
			lvl := c.LevelFor(chk.ID(), pos.Filename)
			if lvl == config.Off {
				continue
			}
			is := report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(), Text: chk.Text(d.Message), Pos: pos, End: loc.End, Source: loc.Source}
			is.SetFix(fixOf(c, u, fset, chk, d.Diagnostic, pos.Filename))
			if is.Rule == fieldAlignment && is.Fix() != nil {
				if why := lits.swapped(d.Pos); why != "" {
					is.LeaveOutFix(why)
				}
			}
			main := len(issues)
			issues = append(issues, is)
			if chk.Linter.Name != "local" {
				var notes []string
				for _, rel := range d.Related {
					if note := relatedNote(sup, pos, rel); note != "" && !slices.Contains(notes, note) {
						notes = append(notes, note)
					}
				}
				issues[main].Note = strings.Join(notes, "\n")
				continue
			}
			// The related information of a Go rule becomes issues of its own, as
			// its author can mean other places to look at.
			for _, rel := range d.Related {
				rloc, ok := sup.place(rel.Pos, rel.End, asAssigned)
				lvl := lvl
				if other := rloc.Pos.Filename; !ok || other != pos.Filename {
					// Its author relies on what it says, so it is not left out
					// without a word.
					if ok {
						there := config.Off
						if s.holds(u.Pkg, other) && report.ShowsIn(other) && !generated(other) {
							if c := s.of(other, u.Pkg); !c.Ignored(other) && s.on(c, chk) {
								there = c.LevelFor(chk.ID(), other)
							}
						}
						if there == config.Off {
							issues[main].Text += "; " + rel.Message
							continue
						}
						lvl = there
					} else {
						rloc = loc
					}
				}
				issues = append(issues, report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(),
					Text: d.Analyzer.Name + "(related information): " + rel.Message, Pos: rloc.Pos, End: rloc.End, Source: rloc.Source, Related: lineOf(rloc.Pos) == lineOf(pos)})
			}
		}
	}
	issues = syntaxAlone(issues)
	kept := issues[:0]
	for _, is := range issues {
		if !s.of(is.Pos.Filename, u.Pkg).Ignored(is.Pos.Filename) {
			kept = append(kept, is)
		}
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(unshown)) {
		errs = append(errs, errors.New(unshown[id]))
	}
	var left []Unshown
	for _, id := range slices.Sorted(maps.Keys(atShadow)) {
		left = append(left, Unshown{Rule: id, Package: u.Pkg.PkgPath, Text: atShadow[id]})
	}
	return kept, errs, left
}

// relatedNote is the line of a note for related information of the finding at pos.
// It is "" on the line of the finding.
func relatedNote(sup *suppressions, pos token.Position, rel analysis.RelatedInformation) string {
	loc, ok := sup.place(rel.Pos, rel.End, asAssigned)
	switch at := loc.Pos; {
	case !ok:
		return rel.Message
	case lineOf(at) == lineOf(pos):
		return ""
	case at.Filename == pos.Filename:
		return fmt.Sprintf("line %d: %s", at.Line, rel.Message)
	case filepath.Dir(at.Filename) == filepath.Dir(pos.Filename):
		return fmt.Sprintf("%s:%d: %s", filepath.Base(at.Filename), at.Line, rel.Message)
	}
	return rel.Message // no path is the same in every checkout, as the cache needs
}

// cgoWrote reports whether the file of u is one that cgo wrote.
func cgoWrote(u *check.Unit, fset *token.FileSet, name string) bool {
	return slices.ContainsFunc(u.Files, func(f *ast.File) bool {
		return fset.PositionFor(f.Package, false).Filename == name && len(f.Comments) > 0 &&
			f.Comments[0].List[0].Text == cgoGenerated
	})
}

// syntaxText is the message of a syntax error without the position, which the
// finding has. It keeps what go/scanner says about the errors after the first.
func syntaxText(err error) string {
	if pos := errPos(err); pos.IsValid() {
		return strings.TrimPrefix(err.Error(), pos.String()+": ")
	}
	return err.Error()
}

// syntaxPosition places a syntax error as placer.reported places a diagnostic.
func syntaxPosition(err error) token.Position {
	pos := errPos(err)
	var parse *check.ParseError
	if filepath.Ext(pos.Filename) != ".go" && errors.As(err, &parse) {
		return parse.Written
	}
	return pos
}
