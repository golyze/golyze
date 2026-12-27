package cli

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// changedBaseline is what a change makes of the baseline.
type changedBaseline struct {
	now *engine.Result
	// records are those of the working tree, by module.
	records map[string]*baseline.Record
}

// newChangedBaseline reads the baselines of the working tree with load.
func newChangedBaseline(now *engine.Result, load func(module string) (*baseline.Record, error)) (*changedBaseline, error) {
	b := &changedBaseline{now, map[string]*baseline.Record{}}
	for _, module := range now.ModuleDirs {
		r, err := load(module)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		if !r.Empty() || len(r.Conflicts) > 0 {
			b.records[module] = r
		}
	}
	return b, nil
}

// resolve gives the records with a conflict the numbers of the code before the change.
func (b *changedBaseline) resolve(ref changed.Reference, edits *changed.Edits) error {
	for module, record := range b.records {
		if len(record.Conflicts) == 0 {
			continue
		}
		before := edits.RecordBefore(module)
		if before == nil {
			return fmt.Errorf("%s: cannot resolve the conflict, since the record at %s cannot be read", escape.Text(record.Conflicts[0]), ref.Name)
		}
		if err := record.Resolve(before); err != nil {
			return err
		}
	}
	return nil
}

// divide takes, from the findings that the change added, those that the baseline
// allows. In code that the change wrote it allows none: that it has them there is an
// edit by hand, or the room that a fix left. A finding that the change caused in
// other code is recorded when its entry has no more than the baseline allows.
func (b *changedBaseline) divide(added []report.Issue, edits *changed.Edits) (left, recorded []report.Issue) {
	if len(b.records) == 0 || len(added) == 0 {
		return added, nil
	}
	all := b.now.Entries()
	for _, is := range added {
		module, e, ok := b.now.EntryOf(is)
		if record := b.records[module]; ok && record != nil && all[module][e] <= record.Violations[e] && !edits.Wrote(is) {
			recorded = append(recorded, is)
		} else {
			left = append(left, is)
		}
	}
	return left, recorded
}

// unrecorded returns those of the old findings in some for which the baseline has no
// room. What the change added is not counted against it, since a new finding does not
// make a recorded one unrecorded.
func (b *changedBaseline) unrecorded(some, old []report.Issue) []report.Issue {
	above := (&engine.Result{Kept: engine.Kept{Issues: old, ModuleDirs: b.now.ModuleDirs}}).Entries()
	for module, record := range b.records {
		above[module] = record.Above(above[module])
	}
	return slices.DeleteFunc(some, func(is report.Issue) bool {
		module, e, ok := b.now.EntryOf(is)
		if !ok || above[module][e] == 0 {
			return true
		}
		above[module][e]--
		return false
	})
}

// grown lists the rules of which the record has more violations than before, in the
// modules with one of dirs. A record in a form of before counts as none, and is not
// compared.
func (b *changedBaseline) grown(repo *changed.Repo, ref changed.Reference, moduleBefore func(string) (string, error), renamed *renamedRules, dirs, only []string) ([]report.RuleCount, error) {
	more := map[string]int{}
	for module, record := range b.records {
		if !slices.Contains(dirs, module) {
			continue
		}
		from, err := moduleBefore(module)
		if err != nil {
			return nil, err
		}
		files, err := repo.FilesAt(ref, baseline.Path(from))
		if err != nil {
			return nil, err
		}
		older, err := repo.FilesAt(ref, filepath.Join(from, ".golyze", "approvals"))
		if err != nil {
			return nil, err
		}
		old, err := baseline.At(from, files)
		if err != nil || len(older) > 0 {
			return nil, nil // what grew cannot be told
		}
		old.Rename(renamed.byModule[module])
		for rule, n := range record.Violations.Totals() {
			more[rule] += n
		}
		for rule, n := range old.Violations.Totals() {
			more[rule] -= n
		}
	}
	var out []report.RuleCount
	for _, rule := range slices.Sorted(maps.Keys(more)) {
		if more[rule] > 0 && (only == nil || slices.Contains(only, rule)) {
			out = append(out, report.RuleCount{Rule: rule, Count: more[rule]})
		}
	}
	return out, nil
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
