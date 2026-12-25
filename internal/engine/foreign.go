package engine

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"path/filepath"
	"slices"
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
	// File: the comment to write is a //golyze:ignore-file, and Below: this one
	// stands below the package clause, where such a comment cannot.
	File, Below bool
	// Scope is what the comment to write covers.
	Scope suppress.Scope
	// All: it is for the findings of every linter. Otherwise Linters are those
	// it is for, and Rules patterns of the IDs of single rules.
	All            bool
	Linters, Rules []string
	Place          report.Place
}

// foreignComments reads the comments to report in a file parsed as it is
// written.
func (s *suppressions) foreignComments(name string, fset *token.FileSet, f *ast.File) []foreignComment {
	if s.honorForeign || s.config.Ignored(name) {
		return nil
	}
	rule, _ := s.config.RuleFor(linters.ForeignSuppression, name)
	if rule.Level == config.Off {
		return nil
	}
	found := suppress.ForeignComments(f, ForeignGosecTags(s.config, name)...)
	if len(found) == 0 || ast.IsGenerated(f) {
		return nil
	}
	// Checks has read the same option without an error.
	allowed, _ := linters.AllowedForeign(rule.Options)
	var out []foreignComment
	for _, c := range found {
		c, ok := c.Except(allowed)
		if !ok {
			continue
		}
		above := c.Comment.Pos() < f.Package
		fc := foreignComment{Pos: fset.PositionFor(c.Comment.Pos(), false), Form: c.Form, File: above || c.AboutFile, Below: !above}
		switch {
		case !fc.File:
			fc.Scope = suppress.ScopeAt(fset, f, c.Group, c.Comment)
		case c.AboutFile || f.Doc == c.Group || c.Tool == "revive" || c.Tool == "godoclint":
			fc.Scope.WholeFile = true
		} // the other tools look only at the code right below
		fc.name(c)
		out = append(out, fc)
	}
	return out
}

// name takes over what a comment is for.
func (fc *foreignComment) name(c suppress.ForeignComment) {
	for _, r := range c.Readings {
		switch {
		case r.Reader == suppress.Nolint && len(r.Names) == 0:
			fc.All = true
		case r.Reader == suppress.Nolint:
			aliases := linters.NolintAliases()
			for _, n := range r.Names {
				n = strings.ToLower(n)
				fc.Linters = append(fc.Linters, cmp.Or(aliases[n], n))
			}
		case len(r.Names) == 0:
			fc.Linters = append(fc.Linters, r.Reader)
		default:
			for _, n := range r.Names {
				fc.Rules = append(fc.Rules, r.Reader+"/"+n)
			}
		}
	}
	for _, check := range c.Checks {
		fc.Rules = append(fc.Rules, "staticcheck/"+check)
	}
}

// names reports whether the comment is for the findings of a rule.
func (fc *foreignComment) names(is report.Issue) bool {
	return fc.All || slices.Contains(fc.Linters, is.Linter) || slices.ContainsFunc(fc.Rules, func(pattern string) bool {
		ok, err := path.Match(pattern, is.Rule)
		return ok && err == nil
	})
}

// reportedForeign lists the package's comments of other tools that no
// //golyze:ignore covers.
func (s *suppressions) reportedForeign(decls *declFinder) []foreignComment {
	if len(s.unit.ParseErrors) > 0 {
		return nil
	}
	var out []foreignComment
	for _, f := range s.files {
		if !f.own {
			continue // its package reports them, if the run lints it
		}
		for _, c := range f.foreign {
			if !s.covers(report.Issue{Rule: linters.ForeignSuppression, Source: c.Pos}) {
				c.Place = decls.at(c.Pos)
				out = append(out, c)
			}
		}
	}
	return out
}

// foreignSuppressions reports the comments of other tools, each with the
// //golyze:ignore comment for those of the run's findings that it is for, but
// for the ones at shadow, since trying a rule changes no other finding.
func foreignSuppressions(l *config.Lookup, comments []foreignComment, found []report.Issue) []report.Issue {
	if len(comments) == 0 {
		return nil
	}
	inFile := map[string][]report.Issue{}
	for _, fc := range comments {
		inFile[fc.Pos.Filename] = nil
	}
	for _, is := range found {
		at := is.Written().Filename
		if _, ok := inFile[at]; ok && is.Linter != "typecheck" && !report.AboutGolyze(is.Linter, is.Rule) && is.Level != config.Shadow.String() {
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
		var rules []string
		for _, is := range inFile[fc.Pos.Filename] {
			if fc.Scope.Covers(is.Written().Line) && fc.names(is) {
				rules = append(rules, is.Rule)
			}
		}
		slices.Sort(rules)
		form, list, where := "//golyze:ignore", strings.Join(slices.Compact(rules), ","), ""
		if fc.File {
			form = "//golyze:ignore-file"
			if fc.Below {
				where = " above the package clause"
			}
		}
		if list == "" {
			list = "<rule> <reason>"
		} else if c.LevelFor(linters.SuppressionReason, fc.Pos.Filename) != config.Off {
			list += " <reason>"
		}
		text := fmt.Sprintf("golyze does not honor %s; write %s %s%s", fc.Form, form, list, where)
		is := ownIssue(linters.ForeignSuppression, c.LevelFor(linters.ForeignSuppression, fc.Pos.Filename), fc.Pos, text)
		is.Place = fc.Place
		out = append(out, is)
	}
	return out
}

// ForeignGosecTags are linters.ForeignGosecTags in a file, whose overrides can
// give the rules of gosec other options.
func ForeignGosecTags(c *config.Config, file string) []string {
	var overrides []int
	if len(c.Overrides) > 0 {
		overrides = c.Matching(file)
	}
	var options []map[string]any
	for _, chk := range linters.Get("gosec").Checks {
		if r, _, ok := c.OptionsIn(chk.ID(), overrides); ok && r.Options != nil {
			options = append(options, r.Options)
		}
	}
	return linters.ForeignGosecTags(options...)
}
