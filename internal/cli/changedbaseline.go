package cli

import (
	"cmp"
	"maps"
	"path/filepath"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

// changedBaseline is what a change makes of the baseline.
type changedBaseline struct {
	now *engine.Result
	// records are those of the working tree, by module.
	records map[string]*baseline.Record
}

// newChangedBaseline reads the baselines of the working tree.
func newChangedBaseline(now *engine.Result) (*changedBaseline, error) {
	b := &changedBaseline{now, map[string]*baseline.Record{}}
	for _, module := range now.ModuleDirs {
		r, err := baseline.Load(module)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		if !r.Empty() {
			b.records[module] = r
		}
	}
	return b, nil
}

// divide takes, from the findings that the change added, those that it also
// allows in the baseline. Room that the baseline had before is not for them:
// neither what a fix left, nor what stands for findings that were there, also
// when the change moved it to another entry. Of an entry with more than the
// change allows, all are left, since golyze cannot tell which ones were meant.
// gone are the findings that the change removed, or that Match could not
// follow, as when their message names a function by its old name.
func (b *changedBaseline) divide(added, gone []report.Issue, before *findings, tree *changed.Tree, moduleBefore func(string) (string, error), renamed *renamedRules) (left, allowed []report.Issue, err error) {
	if len(b.records) == 0 || len(added) == 0 {
		return added, nil, nil
	}
	all := b.now.Entries()
	addedTo := (&engine.Result{Issues: added, ModuleDirs: b.now.ModuleDirs}).Entries()
	was := (&engine.Result{Issues: before.Issues, ModuleDirs: before.ModuleDirs}).Entries()
	goneFrom := (&engine.Result{Issues: gone, ModuleDirs: before.ModuleDirs}).Entries()
	allows := map[string]map[baseline.Entry]bool{}
	for module, record := range b.records {
		from, err := moduleBefore(module)
		if err != nil {
			return nil, nil, err
		}
		dir := tree.Path(from)
		old, err := baseline.Load(dir)
		if err != nil {
			continue // what the change allows cannot be told
		}
		upgrades := old.Upgrades()
		old.Rename(renamed.byModule[module])
		allowedBy := func(now, old *baseline.Record) map[baseline.Entry]bool {
			out, hidden := map[baseline.Entry]bool{}, map[string]int{}
			for e, n := range addedTo[module] {
				existing := max(was[dir][e], all[module][e]-n)
				if n <= now.Allowed(e)-max(old.Allowed(e), existing) {
					out[e] = true
					hidden[e.Rule] += n
				}
			}
			// What was moved here can have been room.
			grown := now.Grown(old, goneFrom[dir])
			maps.DeleteFunc(out, func(e baseline.Entry, _ bool) bool { return hidden[e.Rule] > grown[e.Rule] })
			return out
		}
		allows[module] = allowedBy(record, old)
		if len(upgrades)+len(record.Upgrades()) == 0 {
			continue
		}
		// As written, what golyze migrate moves to a new ID looks like room that the change
		// allows. With the new IDs on both sides alone, an approval under an old ID would
		// pay for room that the new one had before.
		now, err := baseline.Load(module)
		if err != nil {
			return nil, nil, &engine.ConfigError{Err: err}
		}
		if old, err = baseline.Load(dir); err != nil {
			return nil, nil, &engine.ConfigError{Err: err}
		}
		now.Rename(now.Upgrades())
		old.Rename(upgrades)
		old.Rename(renamed.byModule[module])
		upgraded := allowedBy(now, old)
		maps.DeleteFunc(allows[module], func(e baseline.Entry, _ bool) bool { return !upgraded[e] })
	}
	for _, is := range added {
		if module, e, ok := b.now.EntryOf(is); ok && allows[module][e] {
			allowed = append(allowed, is)
		} else {
			left = append(left, is)
		}
	}
	return left, allowed, nil
}

// moduleBefore returns where a module was at the reference.
func moduleBefore(repo *changed.Repo, ref changed.Reference, diff func() (*changed.Diff, error)) func(string) (string, error) {
	return func(module string) (string, error) {
		// Rel resolves the links above a file, not one that is the directory.
		if real, err := filepath.EvalSymlinks(module); err == nil {
			module = real
		}
		if name, ok := repo.Rel(module); ok {
			module = filepath.Join(repo.Root, filepath.FromSlash(name))
		}
		mv, err := findMove(repo, ref, diff, module)
		return cmp.Or(mv.from, module), err
	}
}
