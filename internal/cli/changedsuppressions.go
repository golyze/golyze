package cli

import (
	"cmp"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

// suppressedEntry is an entry of a module's baseline with its suppressions.
type suppressedEntry struct {
	module string
	entry  baseline.Entry
}

// suppressedNow is what of an entry the working tree has, where
// golyze/new-suppression is on.
type suppressedNow struct {
	suppressedEntry
	found   []engine.Suppression
	allowed int
}

func (s *suppressedNow) unapproved() int { return len(s.found) - s.allowed }

// covered reports whether a target covers one of the suppressions, and never
// for an entry that only other builds have, which a run of theirs reports.
func (s *suppressedNow) covered(covers func(report.Issue) (bool, error)) (bool, error) {
	if !slices.ContainsFunc(s.found, func(f engine.Suppression) bool { return !f.LeftOut }) {
		return false, nil
	}
	for _, f := range s.found {
		if ok, err := covers(report.Issue{Pos: f.Pos}); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// unapproved lists the entries that have more suppressions than the baseline
// allows, in the order of the code, also those that only other builds have: a
// change can take a suppression from one kind to the other.
func (b *changedBaseline) unapproved() []*suppressedNow {
	var all []*suppressedNow
	by := map[suppressedEntry]*suppressedNow{}
	for _, s := range b.now.Suppressions {
		module, e, ok := b.now.EntryOfSuppression(s)
		if !ok || !s.On() {
			continue
		}
		key := suppressedEntry{module, e}
		if by[key] == nil {
			by[key] = &suppressedNow{suppressedEntry: key}
			if r := b.records[module]; r != nil {
				by[key].allowed = r.Suppressions[e]
			}
			all = append(all, by[key])
		}
		by[key].found = append(by[key].found, s)
	}
	return slices.DeleteFunc(all, func(s *suppressedNow) bool { return s.unapproved() < 1 })
}

// suppressionsBefore is what the change is compared with.
type suppressionsBefore struct {
	*findings
	tree     *changed.Tree
	moduleAt func(string) (string, error)
	renamed  *renamedRules
	// records are those after the change, by module.
	records map[string]*baseline.Record
	// added reports whether the change added the comment of a suppression, and
	// unread whether its file did not parse before, so that nothing is known of
	// its comments.
	added, unread func(engine.Suppression) bool
}

// divideSuppressions tells which suppressions beyond the baseline are the
// change's: those of an entry that has more of them than before, where the
// change added a comment, or where there are more of the rule in the module. So
// neither a new function name nor a comment that moved with its code counts, as
// long as nobody had approved it, and one that a change takes from an approved
// place to another does.
func divideSuppressions(above []*suppressedNow, before suppressionsBefore) (news, olds []*suppressedNow, err error) {
	type rule struct{ module, id string }
	was, more := map[suppressedEntry]int{}, map[rule]int{}
	counted, old := map[string]map[baseline.Entry]int{}, &engine.Result{ModuleDirs: before.ModuleDirs}
	for _, s := range before.Suppressions {
		if dir, e, ok := old.EntryOfSuppression(s); ok && s.On() {
			if counted[dir] == nil {
				counted[dir] = map[baseline.Entry]int{}
			}
			counted[dir][e]++
		}
	}
	seen := map[string]bool{}
	for _, s := range above {
		if seen[s.module] {
			continue
		}
		seen[s.module] = true
		from, err := before.moduleAt(s.module)
		if err != nil {
			return nil, nil, err
		}
		dir := before.tree.Path(from)
		record, err := baseline.Load(dir)
		if err != nil {
			continue // as if all had been approved
		}
		record.Upgrade(before.records[s.module], before.renamed.inComments)
		record.Rename(before.renamed.byModule[s.module])
		for e, n := range counted[dir] {
			if left := n - record.Suppressions[e]; left > 0 {
				was[suppressedEntry{s.module, e}] = left
				more[rule{s.module, e.Rule}] -= left
			}
		}
	}
	known := func(s *suppressedNow) bool {
		return slices.ContainsFunc(s.found, before.added) || !slices.ContainsFunc(s.found, before.unread)
	}
	for _, s := range above {
		if known(s) {
			more[rule{s.module, s.entry.Rule}] += s.unapproved()
		}
	}
	for _, s := range above {
		added := slices.ContainsFunc(s.found, before.added)
		if known(s) && s.unapproved() > was[s.suppressedEntry] && (added || more[rule{s.module, s.entry.Rule}] > 0) {
			news = append(news, s)
		} else {
			olds = append(olds, s)
		}
	}
	return news, olds, nil
}

// issues are the findings about an entry: about the suppressions that only
// returns true for, or about all when there is none.
func (s *suppressedNow) issues(o engine.Options, only func(engine.Suppression) bool) []report.Issue {
	of := slices.DeleteFunc(slices.Clone(s.found), func(f engine.Suppression) bool { return !only(f) })
	if len(of) == 0 {
		of = s.found
	}
	var out []report.Issue
	for _, f := range of {
		out = append(out, engine.Unapproved(o, s.module, f, s.entry, len(s.found), s.allowed))
	}
	return out
}

// isAdded returns a function that finds the comment of a suppression among those
// that a change added. There is at most one on a line.
func (c *comparison) isAdded(repo *changed.Repo) func(engine.Suppression) bool {
	type line struct {
		file string
		at   int
	}
	name := func(path string) string {
		rel, _ := repo.Rel(path)
		return cmp.Or(rel, path)
	}
	added := map[line]bool{}
	for _, s := range c.suppressions {
		added[line{name(s.File), s.Line}] = true
	}
	return func(s engine.Suppression) bool { return added[line{name(s.Pos.Filename), s.Pos.Line}] }
}

// moves are the entries that the reported ones may have been.
func (b *changedBaseline) moves(news []*suppressedNow, stoodFor func(module, level string) bool) []baseline.Move {
	above := map[string]map[baseline.Entry]int{}
	for _, s := range news {
		if !slices.ContainsFunc(s.found, func(f engine.Suppression) bool {
			return f.Level != config.Shadow.String() && !stoodFor(s.module, f.Level)
		}) {
			continue // none of its comments is shown
		}
		if above[s.module] == nil {
			above[s.module] = map[baseline.Entry]int{}
		}
		above[s.module][s.entry] = s.unapproved()
	}
	var out []baseline.Move
	for _, module := range b.now.ModuleDirs {
		if r := b.records[module]; r != nil && above[module] != nil {
			out = append(out, r.Moves(baseline.Counts{Suppressions: above[module]})...)
		}
	}
	return out
}
