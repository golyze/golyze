package cli

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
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
	return f.withOldFor(f.OldGo, f.Untyped)
}

// withOldFor returns f with what old has for the files in place of its own.
func (f *findings) withOldFor(old *findings, files []string) *findings {
	if len(files) == 0 {
		return f
	}
	in := map[string]bool{}
	for _, name := range files {
		in[name] = true
	}
	merge := func(ours, theirs []string) []string {
		out := slices.DeleteFunc(slices.Clone(ours), func(name string) bool { return in[name] })
		return append(out, slices.DeleteFunc(slices.Clone(theirs), func(name string) bool { return !in[name] })...)
	}
	out := *f
	out.Untyped = merge(f.Untyped, old.Untyped)
	out.Issues = slices.DeleteFunc(slices.Clone(f.Issues), func(is report.Issue) bool { return in[is.Pos.Filename] })
	for _, is := range old.Issues {
		if in[is.Pos.Filename] {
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
	return f.withOldAsWellFor(f.OldGo, f.ImportsUntyped)
}

// withOldAsWellFor returns f with what only old has for the files.
func (f *findings) withOldAsWellFor(old *findings, files []string) *findings {
	if len(files) == 0 {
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
	for _, name := range files {
		affected[name] = true
	}
	have := map[place]int{}
	for _, is := range f.Issues {
		have[at(is)]++
	}
	out := *f
	out.Issues = slices.Clone(f.Issues)
	for _, is := range old.Issues {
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

// raisedLine has the old findings of a module that only its raised `go` line shows.
type raisedLine struct {
	report.RaisedGo
	module  string
	found   []report.Issue
	command escape.Command // the one in Text, if there is one
}

// shows divides the findings that only the raised lines show by line, without those of
// the rules that failed with the old ones, of which golyze cannot tell the number.
func (r *raisedGo) shows(found []report.Issue, failed []string) []*raisedLine {
	var out []*raisedLine
	for _, l := range r.lines {
		in := &raisedLine{module: filepath.Dir(l.Pos.Filename)}
		for _, is := range found {
			module, e, ok := r.now.EntryOf(is)
			if ok && module == in.module && !slices.Contains(failed, e.Rule) {
				in.found = append(in.found, is)
			}
		}
		if len(in.found) == 0 {
			continue
		}
		in.Pos, in.Text = l.Pos, fmt.Sprintf("go went from %s to %s, which shows ", l.From, l.To)
		out = append(out, in)
	}
	return out
}

func (c *comparison) describeRaisedGo(updates *updateCommands) {
	for _, r := range c.raisedGo {
		rules, text, command := inOldCode(c.now, r.found, updates.in(r.module))
		r.Rules, r.command = rules, command
		r.Text += text + orGoTest(rules)
	}
}

// inOldCode says of findings that the code before the change has, but no run on it
// would have shown, how many there are and which command records them, if one does.
func inOldCode(now *engine.Result, found []report.Issue, update *moduleRecording) (counts []report.RuleCount, text string, command escape.Command) {
	does, byRule := "lists", map[string]int{}
	for _, is := range found {
		if is.Level == "error" {
			does = "fails on"
		}
		_, e, _ := now.EntryOf(is)
		byRule[e.Rule]++
	}
	them, theyAre := "them", "they are"
	if len(found) == 1 {
		them, theyAre = "it", "it is"
	}
	var rules []string
	for _, rule := range slices.Sorted(maps.Keys(byRule)) {
		counts = append(counts, report.RuleCount{Rule: rule, Count: byRule[rule]})
		rules = append(rules, fmt.Sprintf("%s %d", rule, byRule[rule]))
	}
	text = fmt.Sprintf("%s in code from before this change (%s); golyze run %s %s until ", count(len(found), "finding"), strings.Join(rules, ", "), does, them)
	if update.none {
		text += theyAre + " fixed or recorded"
		if update.elsewhere {
			text += "; " + baseline.RecordsWhenSame(them)
		}
		return counts, text, escape.Command{}
	}
	command = update.command(filesOf(found))
	return counts, text + command.Raw() + " records " + them, command
}

// orGoTest continues inOldCode after a change of the build: go test runs some of the checks
// of govet itself, whatever golyze has recorded.
func orGoTest(rules []report.RuleCount) string {
	n, vet := 0, false
	for _, r := range rules {
		n += r.Count
		vet = vet || strings.HasPrefix(r.Rule, "govet/")
	}
	switch {
	case !vet:
		return ""
	case n == 1:
		return ", and go test can fail on it too"
	}
	return ", and go test can fail on them too"
}
