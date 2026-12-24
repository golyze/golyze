package baseline

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/escape"
)

// Compaction is what `golyze baseline compact` makes of a record.
type Compaction struct {
	// Before and After are what the record allows.
	Before, After Total
	// Unseen is how much of After the run could not check.
	Unseen Total
	// Folded is the number of approval files that become part of snapshots.
	Folded int
	// Configured: the summary of the configurations changes. Weaker is what of
	// them nobody accepted, so that it stays as it was there.
	Configured bool
	Weaker     []ConfigChange
	// Rules are the parts of rules, by Dir and Key, that are not as somebody
	// accepted them, so that their hashes stay. RulesIn are the directories
	// whose record of their rules changes.
	Rules   []RulePart
	RulesIn []string

	record  *Record
	changes []change
}

// change is what a file gets instead of its content; nil is no file.
type change struct {
	path     string
	old, new []byte
}

const snapshotComment = "The %s that the baseline allows. Only `golyze baseline compact` writes this file.\n# <package directory>:<declaration>:<rule>: how many"

// readmeName is a file that stays beside the approval files. Without one, git
// takes a compaction that folds in all of them for a renamed directory, and
// reports a conflict for each approval that a branch adds to the old one.
const readmeName = "README.md"

const readme = `Each file here allows more violations or suppressions than the baseline had before, a weaker configuration, a change
to what a rule of this repository detects, or a new ID for a rule.
` + "`golyze approve`" + `, ` + "`golyze baseline record`" + `, ` + "`golyze baseline move`" + `, ` + "`golyze rule rename`" + ` and ` + "`golyze migrate`" + ` add them, and
` + "`golyze baseline compact`" + ` folds them into ` + "`.golyze/baseline`" + ` and ` + "`.golyze/config`" + `.

Keep this file: without it, git can report conflicts when a pull request that adds a file here is merged after a
compaction.
`

// Compact puts the record into one snapshot for each package. found has the
// number of each entry in the code, and unseen tells of an entry that has fewer
// than the record whether the run could not see all of its violations or, with
// suppressions, of those. Such an entry keeps its number; the others are
// lowered, and none is raised.
//
// The configurations are recorded as they are now, but for what is weaker without
// an approval, and so is what the rules detect. A rule can be in another
// directory, whose record gets that and nothing else.
//
// It fails when that would allow more of a rule in total. Two branches that
// each moved one entry leave it below zero, which no snapshot can say.
func (r *Record) Compact(found Counts, unseen func(e Entry, suppressions bool) bool, configs Configs, rules Rules) (*Compaction, error) {
	c := &Compaction{Folded: len(r.Files) - r.snapshots, record: r}
	packages := map[string]*Counts{}
	in := func(dir string) *Counts {
		if packages[dir] == nil {
			packages[dir] = &Counts{map[Entry]int{}, map[Entry]int{}}
		}
		return packages[dir]
	}
	var err error
	c.Before.Violations, c.After.Violations, c.Unseen.Violations, err = r.lower("violations", r.Violations, found.Violations,
		func(e Entry) bool { return unseen(e, false) }, func(e Entry, n int) { in(e.Dir).Violations[e] = n })
	if err != nil {
		return nil, err
	}
	c.Before.Suppressions, c.After.Suppressions, c.Unseen.Suppressions, err = r.lower("suppressions", r.Suppressions, found.Suppressions,
		func(e Entry) bool { return unseen(e, true) }, func(e Entry, n int) { in(e.Dir).Suppressions[e] = n })
	if err != nil {
		return nil, err
	}
	had := map[string][]byte{}
	for _, f := range r.Files[r.snapshots:] {
		c.changes = append(c.changes, change{path: f.Path, old: f.Data})
	}
	for _, f := range r.Files[:r.snapshots] {
		had[f.Path] = f.Data
	}
	want := map[string][]byte{}
	if path := r.readmePath(); c.Folded > 0 && !exists(path) {
		want[path] = []byte(readme)
	}
	for dir, entries := range packages {
		want[filepath.Join(r.root, dirName, baselineDir, filepath.FromSlash(dir), snapshotName)] = format(fmt.Sprintf(snapshotComment, entries.kinds()), *entries)
	}
	doc, used, left, err := r.tighten(configs)
	if err != nil {
		return nil, err
	}
	if doc.Rules, err = r.compactRules(c, used, rules); err != nil {
		return nil, err
	}
	summary, err := formatSummary(doc)
	if err != nil {
		return nil, err
	}
	if c.Weaker = left; summary != nil {
		want[r.summaryPath()] = summary
	}
	if c.Configured, err = r.differs(c, doc); err != nil {
		return nil, err
	}
	for _, path := range slices.Sorted(maps.Keys(had)) {
		if want[path] == nil {
			c.changes = append(c.changes, change{path: path, old: had[path]})
		}
	}
	for _, path := range slices.Sorted(maps.Keys(want)) {
		if !bytes.Equal(had[path], want[path]) {
			c.changes = append(c.changes, change{path, had[path], want[path]})
		}
	}
	return c, nil
}

func (r *Record) readmePath() string {
	return filepath.Join(r.root, dirName, approvalsDir, readmeName)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// lower gives keep the new number of each entry that has one left, and returns
// the sums: of what the record had, of what is left, and of what of that is
// unseen.
func (r *Record) lower(what string, had, found map[Entry]int, unseen func(Entry) bool, keep func(Entry, int)) (before, after, unchecked int, err error) {
	net := map[string]int{}
	for e, n := range had {
		net[e.Rule] += n
		if n < 1 {
			continue
		}
		before += n
		if found[e] < n {
			if unseen(e) {
				unchecked += n - found[e]
			} else {
				n = found[e]
			}
		}
		if n > 0 {
			after += n
			net[e.Rule] -= n
			keep(e, n)
		}
	}
	for _, e := range slices.SortedFunc(maps.Keys(had), compare) {
		if had[e] < 0 && net[e.Rule] < 0 {
			return 0, 0, 0, fmt.Errorf("%q is at %d, since more was moved away from it than it had, and folded in, that would allow more %s of the rule than now: correct the files in %s that move it, so that they take away no more than it had and add as many", e, had[e], what, escape.Text(filepath.Join(r.root, dirName, approvalsDir)))
		}
	}
	return before, after, unchecked, nil
}

// Changes reports whether there is anything to write.
func (c *Compaction) Changes() bool { return len(c.changes) > 0 }

// Write changes the files, all of them or none. It fails when one is not as it
// was read. An approval file that came since is left alone.
func (c *Compaction) Write() (err error) {
	defer func() {
		if err != nil {
			err = printable(err)
		}
	}()
	for _, ch := range c.changes {
		data, err := os.ReadFile(ch.path)
		if err != nil && (ch.old != nil || !errors.Is(err, fs.ErrNotExist)) {
			return err
		}
		if !bytes.Equal(data, ch.old) || err == nil && ch.old == nil {
			return fmt.Errorf("%s changed while golyze was working; run it again", ch.path)
		}
	}
	// What can fail for want of space or rights comes first.
	for _, ch := range c.changes {
		if ch.new == nil {
			continue
		}
		defer func() { _ = os.Remove(staged(ch.path)) }()
		if err := os.MkdirAll(filepath.Dir(ch.path), 0o755); err != nil {
			return err
		}
		if err := stage(ch); err != nil {
			return err
		}
	}
	done := 0
	defer func() {
		if err != nil {
			for _, ch := range c.changes[:done] {
				err = errors.Join(err, ch.undo())
			}
		}
	}()
	// The removals are before the new snapshots: killed in between, golyze
	// leaves a record that allows too little, which a run shows, and never one
	// that counts an approval twice.
	for _, ch := range c.changes {
		if ch.new == nil {
			err = os.Remove(ch.path)
		} else {
			err = os.Rename(staged(ch.path), ch.path)
		}
		if err != nil {
			return err
		}
		done++
	}
	for _, ch := range c.changes {
		if ch.new == nil {
			c.record.removeEmpty(filepath.Dir(ch.path))
		}
	}
	return nil
}

func staged(path string) string { return filepath.Join(filepath.Dir(path), "."+snapshotName+".new") }

// stage writes a file of its own, whatever has its name, such as one that an
// interrupted run left or a link to another file.
func stage(ch change) error {
	if err := os.Remove(staged(ch.path)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(staged(ch.path), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.Write(ch.new)
	return errors.Join(err, f.Close())
}

func (ch change) undo() error {
	if ch.old == nil {
		return os.Remove(ch.path)
	}
	return os.WriteFile(ch.path, ch.old, 0o644)
}

// removeEmpty removes a directory and those above it that are empty then, up to
// the one with everything that golyze commits.
func (r *Record) removeEmpty(dir string) {
	for ; dir != filepath.Join(r.root, dirName) && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}
}
