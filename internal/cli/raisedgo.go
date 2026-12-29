package cli

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

// raisedGo finds the `go` lines that a change raised, for lintBefore and for the
// lines about the findings that only they show.
type raisedGo struct {
	repo *changed.Repo
	diff *changed.Diff
	now  *engine.Result
	// moduleBefore returns where a module was.
	moduleBefore func(module string) (string, error)

	lines []*engine.RaisedGo
}

// find compares the go.mod files that the change edited with those in the tree.
func (r *raisedGo) find(tree *changed.Tree) error {
	r.lines = nil
	edited := map[string]bool{}
	for _, name := range r.diff.Changed() {
		if path.Base(name) == "go.mod" {
			edited[name] = true
		}
	}
	if len(edited) == 0 {
		return nil
	}
	for _, module := range r.now.ModuleDirs {
		if name, ok := r.repo.Rel(filepath.Join(module, "go.mod")); !ok || !edited[name] {
			continue
		}
		from, err := r.moduleBefore(module)
		if err != nil {
			return err
		}
		if line := engine.RaisedGoLine(tree.Path(from), module); line != nil {
			r.lines = append(r.lines, line)
		}
	}
	return nil
}

// later returns the raised versions by the module path before the change.
func (r *raisedGo) later() map[string]string {
	out := map[string]string{}
	for _, l := range r.lines {
		out[l.Was] = l.To
	}
	return out
}

// withoutConditionsWhereTheyBreak returns f, but what OldGo has for the files that do
// not type-check with the raised lines and with the files in the build. If they did
// before the change, that they do not now is new. By file, since a directory can also
// hold a test package that was broken before.
func (f *findings) withoutConditionsWhereTheyBreak() *findings {
	if len(f.Untyped) == 0 {
		return f
	}
	broken := map[string]bool{}
	for _, name := range f.Untyped {
		broken[name] = true
	}
	out := *f
	out.Untyped = slices.DeleteFunc(slices.Clone(f.OldGo.Untyped), func(name string) bool { return !broken[name] })
	out.Issues = slices.DeleteFunc(slices.Clone(f.Issues), func(is report.Issue) bool { return broken[is.Pos.Filename] })
	for _, is := range f.OldGo.Issues {
		if broken[is.Pos.Filename] {
			out.Issues = append(out.Issues, is)
		}
	}
	report.Sort(out.Issues)
	return &out
}

// withOldWhereImportsBreak adds what OldGo has for the files whose packages import one
// that withoutConditionsWhereTheyBreak is about: a finding that depends on facts of that
// one is missing in f.
func (f *findings) withOldWhereImportsBreak() *findings {
	if len(f.ImportsUntyped) == 0 {
		return f
	}
	type place struct {
		file         string
		line, column int
		rule         string
	}
	at := func(is report.Issue) place {
		return place{is.Pos.Filename, is.Pos.Line, is.Pos.Column, is.Rule}
	}
	affected := map[string]bool{}
	for _, name := range f.ImportsUntyped {
		affected[name] = true
	}
	have := map[place]int{}
	for _, is := range f.Issues {
		have[at(is)]++
	}
	out := *f
	out.Issues = slices.Clone(f.Issues)
	for _, is := range f.OldGo.Issues {
		if !affected[is.Pos.Filename] {
			continue
		}
		// A second copy would let a new finding pass as an old one.
		if have[at(is)] > 0 {
			have[at(is)]--
			continue
		}
		out.Issues = append(out.Issues, is)
	}
	report.Sort(out.Issues)
	return &out
}

// in reports whether the change raised the line of a module.
func (r *raisedGo) in(module string) bool {
	return slices.ContainsFunc(r.lines, func(l *engine.RaisedGo) bool { return filepath.Dir(l.Pos.Filename) == module })
}

// shows describes the findings that only the raised lines show, without those of
// the rules that failed with the old ones, of which golyze cannot tell the number.
func (r *raisedGo) shows(found []report.Issue, failed []string) []report.RaisedGo {
	var out []report.RaisedGo
	for _, l := range r.lines {
		var shown []report.Issue
		for _, is := range found {
			module, e, ok := r.now.EntryOf(is)
			if ok && module == filepath.Dir(l.Pos.Filename) && !slices.Contains(failed, e.Rule) {
				shown = append(shown, is)
			}
		}
		if len(shown) == 0 {
			continue
		}
		raised := report.RaisedGo{Pos: l.Pos, Command: updateFor(r.now.Tags, shown)}
		raised.Rules, raised.Text = inOldCode(r.now, shown, raised.Command)
		raised.Text = fmt.Sprintf("go went from %s to %s, which shows %s", l.From, l.To, raised.Text)
		out = append(out, raised)
	}
	return out
}

// inOldCode says of findings that the code before the change has, but no run on it
// would have shown, how many there are and that command records them.
func inOldCode(now *engine.Result, found []report.Issue, command string) ([]report.RuleCount, string) {
	does, byRule := "lists", map[string]int{}
	for _, is := range found {
		if is.Level == "error" {
			does = "fails on"
		}
		_, e, _ := now.EntryOf(is)
		byRule[e.Rule]++
	}
	them, vet := "them", false
	if len(found) == 1 {
		them = "it"
	}
	var counts []report.RuleCount
	var rules []string
	for _, rule := range slices.Sorted(maps.Keys(byRule)) {
		counts = append(counts, report.RuleCount{Rule: rule, Count: byRule[rule]})
		rules = append(rules, fmt.Sprintf("%s %d", rule, byRule[rule]))
		vet = vet || strings.HasPrefix(rule, "govet/")
	}
	text := fmt.Sprintf("%s in code from before this change (%s); golyze run %s %s until %s records %s",
		count(len(found), "finding"), strings.Join(rules, ", "), does, them, command, them)
	if vet {
		// It runs some of these checks itself, whatever golyze has recorded.
		text += ", and go test can fail on " + them + " too"
	}
	return counts, text
}
