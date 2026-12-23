package engine

import (
	"cmp"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// Suppression is one rule ID of a //golyze:ignore or //golyze:ignore-file
// comment without a mistake.
type Suppression struct {
	Pos          token.Position // of the rule ID
	Rule, Reason string
	// Level is that of golyze/new-suppression in the file.
	Level string
	// Place is what the baseline counts it by.
	Place report.Place
	// LeftOut: it is in a file that the build of the run leaves out.
	LeftOut bool
}

// On reports whether golyze/new-suppression looks at the suppression.
func (s Suppression) On() bool { return s.Level != config.Off.String() }

// suppressionsOf lists the suppressions of the files that a run found, sorted.
func suppressionsOf(l *config.Lookup, uses []ruleUse) []Suppression {
	var out []Suppression
	seen := map[token.Position]bool{}
	for _, u := range uses {
		if seen[u.Pos] { // variants of a package share files
			continue
		}
		seen[u.Pos] = true
		s := Suppression{Pos: u.Pos, Rule: u.Rule, Reason: u.Reason, Level: config.Off.String(), Place: u.Place}
		if u.File {
			s.Place.Decl = baseline.WholeFile(u.Pos.Filename)
		}
		// A file of a package outside the run can have one that is broken.
		if c, err := l.In(filepath.Dir(u.Pos.Filename)); err == nil {
			s.Level = c.LevelFor(linters.NewSuppression, u.Pos.Filename).String()
		}
		out = append(out, s)
	}
	sortSuppressions(out)
	return out
}

func sortSuppressions(found []Suppression) {
	slices.SortFunc(found, func(a, b Suppression) int {
		return cmp.Or(cmp.Compare(a.Pos.Filename, b.Pos.Filename), a.Pos.Line-b.Pos.Line, a.Pos.Column-b.Pos.Column)
	})
}

// EntryOfSuppression returns the module directory and the entry that the
// baseline of a run counts a suppression in, if it does.
func (r *Result) EntryOfSuppression(s Suppression) (string, baseline.Entry, bool) {
	return entryOfSuppression(s, r.modules())
}

func entryOfSuppression(s Suppression, modules map[string]bool) (string, baseline.Entry, bool) {
	return entryOf(report.Issue{Rule: s.Rule, Level: config.Error.String(), Place: s.Place}, modules)
}

func countSuppressions(found []Suppression, modules map[string]bool) map[string]map[baseline.Entry]int {
	out := map[string]map[baseline.Entry]int{}
	for _, s := range found {
		if module, e, ok := entryOfSuppression(s, modules); ok {
			if out[module] == nil {
				out[module] = map[baseline.Entry]int{}
			}
			out[module][e]++
		}
	}
	return out
}

// Suppressed counts the suppressions of a run with Compare that want returns
// true for by the entries of the baseline, for the directory of each main
// module.
func (r *Result) Suppressed(want func(Suppression) bool) map[string]map[baseline.Entry]int {
	return countSuppressions(OfTheBuild(slices.DeleteFunc(slices.Clone(r.Suppressions), func(s Suppression) bool { return !want(s) })), r.modules())
}

// unapproved reports, of the suppressions to report, those of the entries that
// have more than the records allow, and returns by how many. counted has all of
// the packages, also when only a file of one is reported.
func (b baselines) unapproved(o Options, reported, counted []Suppression) ([]report.Issue, map[string]map[baseline.Entry]int) {
	modules := map[string]bool{}
	for module := range b {
		modules[module] = true
	}
	if len(modules) == 0 || !slices.ContainsFunc(reported, Suppression.On) {
		return nil, nil
	}
	reported, counts := OfTheBuild(onlyOn(reported)), countSuppressions(OfTheBuild(onlyOn(counted)), modules)
	var out []report.Issue
	above := map[string]map[baseline.Entry]int{}
	for _, s := range reported {
		module, e, ok := entryOfSuppression(s, modules)
		if !ok {
			continue
		}
		allowed, count := b[module].Suppressions[e], counts[module][e]
		if count <= allowed {
			continue
		}
		out = append(out, Unapproved(o, module, s, e, count, allowed))
		if s.Level != config.Shadow.String() {
			if above[module] == nil {
				above[module] = map[baseline.Entry]int{}
			}
			above[module][e] = count - allowed
		}
	}
	return out, above
}

// Unapproved is the finding about a suppression of an entry that has count of
// them, of which allowed are approved.
func Unapproved(o Options, module string, s Suppression, e baseline.Entry, count, allowed int) report.Issue {
	text := "this suppression is not approved"
	if allowed > 0 {
		// Which of them were approved is not recorded.
		verb := "are"
		if count-allowed == 1 {
			verb = "is"
		}
		text = fmt.Sprintf("%d of the %d suppressions of %s in %s %s not approved", count-allowed, count, e.Rule, e.Decl, verb)
	}
	is := report.Issue{Rule: linters.NewSuppression, Linter: report.OwnLinter, Level: s.Level, Text: text, Pos: s.Pos, Place: s.Place}
	command := "golyze approve " + baseline.ShellQuote(e.String())
	if c := o.lookup().Every(); c != nil && c.Path != "" {
		path := c.Path
		if root, err := baseline.ModuleRoot(o.Dir); err != nil || root != module {
			path, _ = filepath.Abs(path)
		} else if rel, err := filepath.Rel(o.Dir, path); err == nil && len(rel) < len(path) {
			path = rel
		}
		command += " --config " + baseline.ShellQuote(path)
	}
	reason := s.Reason
	if reason == "" || !baseline.Printable(reason) {
		reason = "..."
	}
	command = baseline.CommandIn(o.Dir, module, command+" --reason "+baseline.ShellQuote(reason))
	is.Hint = "fix the code; if it cannot be fixed, ask the user, and after they agree run:\n" + command
	if !baseline.Printable(command) {
		is.Hint = "fix the code; it cannot be approved, because a path has a character that cannot be printed"
	}
	return is
}
