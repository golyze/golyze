package engine

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

// foreignComment is a suppression comment of another tool that
// golyze/foreign-suppression reports. What it says to write instead depends on
// the findings of the whole run.
type foreignComment struct {
	Pos  token.Position
	Form string
	// Part is what the message is about when analyzers read the rest of the comment.
	Part []string
	// File: the comment to write is a //golyze:ignore-file, and Below: this one
	// stands below the package clause, where such a comment cannot.
	File, Below bool
	// Scope is what the comment to write covers.
	Scope suppress.Scope
	// Body: golangci-lint takes this one to be for these lines, which can be more.
	Body suppress.Lines
	// Untyped: rules may not have run on its package.
	Untyped bool
	// All: it is for the findings of every linter. Otherwise Linters are those
	// it is for, and Rules patterns of the IDs of single rules.
	All            bool
	Linters, Rules []string
	// Nolint are the names in a //nolint, in lower case. A Go rule called like
	// one counts as that linter.
	Nolint []string
	Place  report.Place
	// End is where the comment ends. A finding there is not about it: code can
	// follow a /* */ one, and whitespace reports an empty line after it there.
	End report.End
	// Alone: no code stands before it on its line.
	Alone bool
}

// foreignComments reads the comments to report in a file parsed as it is
// written.
func (s *suppressions) foreignComments(name string, fset *token.FileSet, f *ast.File) []foreignComment {
	if s.config.Ignored(name) {
		return nil
	}
	rule, _ := s.config.RuleFor(linters.ForeignSuppression, name)
	if rule.Level == config.Off {
		return nil
	}
	found := suppress.ForeignComments(f)
	if len(found) == 0 || ast.IsGenerated(f) {
		return nil
	}
	// Checks has read the same option without an error.
	allowed, _ := linters.AllowedForeign(rule.Options)
	rules := GoRuleNames()
	var out []foreignComment
	for _, c := range found {
		c, _, ok := c.Split(rules)
		if !ok || slices.Contains(allowed, c.Word()) {
			continue
		}
		above := c.Comment.Pos() < f.Package
		fc := foreignComment{Pos: fset.PositionFor(c.Comment.Pos(), false), Form: c.Form, Part: c.Part, File: above || c.AboutFile, Below: !above}
		switch {
		case !fc.File:
			fc.Scope = suppress.ScopeAt(fset, f, c.Group, c.Comment)
		case c.AboutFile || f.Doc == c.Group:
			fc.Scope.WholeFile = true
		} // any other one is only for the code right below
		fc.name(c)
		fc.Alone = !suppress.FollowsCode(fset, f, c.Comment)
		if fc.Alone && !fc.File && slices.ContainsFunc(c.Readings, func(r suppress.Foreign) bool { return r.Reader == suppress.Nolint }) {
			fc.Body, _ = suppress.NolintLines(fset, f, c.Comment)
		}
		end := fset.PositionFor(suppress.CommentEnd(fset.File(c.Comment.Pos()), c.Comment), false)
		fc.End = report.End{Line: end.Line, Column: end.Column}
		out = append(out, fc)
	}
	return out
}

// name takes over what a comment is for.
func (fc *foreignComment) name(c suppress.ForeignComment) {
	for _, r := range c.Readings {
		switch {
		case r.Reader != suppress.Nolint:
			fc.Linters = append(fc.Linters, r.Reader)
		case len(r.Names) == 0:
			fc.All = true
		default:
			aliases := linters.NolintAliases()
			for _, n := range r.Names {
				n = strings.ToLower(n)
				fc.Linters = append(fc.Linters, cmp.Or(aliases[n], n))
				fc.Nolint = append(fc.Nolint, n)
			}
		}
	}
	for _, check := range c.Checks {
		fc.Rules = append(fc.Rules, "staticcheck/"+check)
	}
}

// names reports whether the comment is for the findings of a rule.
func (fc *foreignComment) names(is report.Issue) bool {
	if fc.All || slices.Contains(fc.Linters, is.Linter) {
		return true
	}
	if added, ok := strings.CutPrefix(is.Rule, "local/"); ok && slices.Contains(fc.Nolint, strings.ToLower(added)) {
		return true
	}
	return slices.ContainsFunc(fc.Rules, func(pattern string) bool {
		ok, err := path.Match(pattern, is.Rule)
		return ok && err == nil
	})
}

func (fc *foreignComment) namesRule(id string) bool {
	linter, _, _ := strings.Cut(id, "/")
	return fc.names(report.Issue{Linter: linter, Rule: id})
}

// about reports whether a finding in the comment's file is about the comment,
// and so gone once another one replaces it.
func (fc *foreignComment) about(is report.Issue) bool {
	at := is.Written()
	// A Go rule reports there about the whole file, with or without a comment.
	if is.Linter == "local" && at.Line == 1 && at.Column == 1 {
		return false
	}
	switch {
	// ST1000 reports a package comment at its line and, with none left there,
	// that it is missing.
	case is.Rule == "staticcheck/ST1000" || at.Line < fc.Pos.Line || at.Line > fc.End.Line:
		return false
	case at.Line == fc.End.Line && at.Column >= fc.End.Column:
		return false
	case at.Line == fc.Pos.Line && at.Column < fc.Pos.Column:
		return fc.Alone
	}
	return true
}

// reportedForeign lists the package's comments of other tools that no
// //golyze:ignore covers, and a finding for each of the others. That one has no text: a
// comparison knows it by the comment.
func (s *suppressions) reportedForeign(decls *declFinder) (out []foreignComment, suppressed []report.Issue) {
	if len(s.unit.ParseErrors) > 0 {
		return nil, nil
	}
	for _, f := range s.files {
		if !f.own {
			continue // its package reports them, if the run lints it
		}
		for _, c := range f.foreign {
			covered := s.covers(report.Issue{Rule: linters.ForeignSuppression, Source: c.Pos})
			c.Place, c.Untyped = decls.at(c.Pos), s.unit.Untyped()
			if !covered {
				out = append(out, c)
				continue
			}
			level := s.config.LevelFor(linters.ForeignSuppression, c.Pos.Filename)
			is := ownIssue(linters.ForeignSuppression, level, c.Pos, "")
			is.Place, is.WholeFile, is.Suppressed = c.Place, c.File, true
			suppressed = append(suppressed, is)
		}
	}
	return out, suppressed
}

// foreignSuppressions reports the comments of other tools, each with the
// //golyze:ignore comment for those of the run's findings that it is for, but
// for the ones at shadow, since trying a rule changes no other finding. failed
// are the rules that did not run everywhere.
func foreignSuppressions(l *config.Lookup, comments []foreignComment, found []report.Issue, failed []string) []report.Issue {
	if len(comments) == 0 {
		return nil
	}
	inFile := map[string][]report.Issue{}
	replaced := map[string][]foreignComment{}
	for _, fc := range comments {
		replaced[fc.Pos.Filename] = append(replaced[fc.Pos.Filename], fc)
	}
	for _, is := range found {
		at := is.Written().Filename
		cs, ok := replaced[at]
		if ok && is.Linter != "typecheck" && !report.AboutGolyze(is.Linter, is.Rule) && is.Level != config.Shadow.String() &&
			!slices.ContainsFunc(cs, func(fc foreignComment) bool { return fc.about(is) }) {
			inFile[at] = append(inFile[at], is)
		}
	}
	var out []report.Issue
	seen := map[token.Position]bool{}
	for _, fc := range comments {
		if seen[fc.Pos] { // variants of a package share files
			continue
		}
		seen[fc.Pos] = true
		// As for unusedSuppressions, it was read without an error.
		c, _ := l.In(filepath.Dir(fc.Pos.Filename))
		var here []string
		inBody := map[int][]string{} // by line
		for _, is := range inFile[fc.Pos.Filename] {
			switch line := is.Written().Line; {
			case !fc.names(is):
			case fc.Scope.Covers(line):
				here = append(here, is.Rule)
			case fc.Body.From <= line && line <= fc.Body.To:
				inBody[line] = append(inBody[line], is.Rule)
			}
		}
		reason := ""
		if c.LevelFor(linters.SuppressionReason, fc.Pos.Filename) != config.Off {
			reason = " <reason>"
		}
		var do string
		then := ", and " + fc.remove("this comment")
		switch {
		case len(here) > 0 && !fc.File:
			do = "write //golyze:ignore " + ruleList(here) + reason + then
		case len(here) > 0:
			do = "write //golyze:ignore-file " + ruleList(here) + reason
			if fc.Below {
				do += " above the package clause"
			}
			do += then
		case len(inBody) > 0:
			do = "it is for findings inside the code below, so write " + atLines(inBody, reason) + then
		case fc.Alone && !fc.Scope.WholeFile && len(fc.Scope.Covered) == 0:
			do = "no code starts on the next line; " + fc.remove("it")
		case fc.Untyped || slices.ContainsFunc(failed, fc.namesRule):
			do = "not every rule could run here: fix that first, then run golyze again to see what to do"
		default:
			do = "this run has no error or warning that it is for; " + fc.remove("it")
		}
		form := fc.Form
		if len(fc.Part) > 0 {
			form += " for " + strings.Join(fc.Part, ",")
		}
		text := fmt.Sprintf("golyze does not honor %s; %s", form, do)
		is := ownIssue(linters.ForeignSuppression, c.LevelFor(linters.ForeignSuppression, fc.Pos.Filename), fc.Pos, text)
		is.Place, is.WholeFile = fc.Place, fc.File
		out = append(out, is)
	}
	return out
}

// remove says to take the comment out, which the text calls it. golyze cannot tell
// whether the repository runs another tool that needs the comment, so it names the condition.
func (fc *foreignComment) remove(it string) string {
	do, reader := "remove "+it, "golangci-lint"
	if len(fc.Part) > 0 {
		do = "take " + strings.Join(fc.Part, ",") + " out of " + it
	}
	if fc.Form != "//nolint" {
		reader = "staticcheck"
	}
	return do + " if the repository runs no linter that reads it, such as " + reader
}

func ruleList(ids []string) string {
	return strings.Join(slices.Compact(slices.Sorted(slices.Values(ids))), ",")
}

// atLines names the comments to write for the findings on some lines.
func atLines(found map[int][]string, reason string) string {
	const limit = 5 // more lines would hide what to do
	lines := slices.Sorted(maps.Keys(found))
	more := len(lines) - limit
	if more == 1 {
		more = 0
	}
	if more > 0 {
		lines = lines[:limit]
	}
	var lists []string
	at := map[string][]string{} // the lines, by the rules to name there
	for _, line := range lines {
		list := ruleList(found[line])
		if at[list] == nil {
			lists = append(lists, list)
		}
		at[list] = append(at[list], strconv.Itoa(line))
	}
	var out []string
	for _, list := range lists {
		on := "line "
		if len(at[list]) > 1 {
			on = "lines "
		}
		out = append(out, "//golyze:ignore "+list+reason+" at "+on+strings.Join(at[list], ", "))
	}
	text := strings.Join(out, " and ")
	if more > 0 {
		text += fmt.Sprintf(", and likewise at %d more lines", more)
	}
	return text
}
