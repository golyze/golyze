package baseline

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
)

// Update is what the files of a record become with other numbers: all of them, or
// none.
type Update struct {
	record *Record
	files  []fix.File
}

// With returns what makes the record these numbers. An entry without violations goes,
// and so does the file of a rule that has no entry.
func (r *Record) With(violations Counts) (*Update, error) {
	rules, want := map[string]Counts{}, map[string][]byte{}
	for _, e := range slices.SortedFunc(maps.Keys(violations), compare) {
		n := violations[e]
		if n < 1 {
			continue
		}
		// golyze could not read it back.
		if _, err := ParseEntry(e.String()); err != nil {
			return nil, err
		}
		if n > most {
			return nil, fmt.Errorf(`"%s" has %d violations, and golyze records at most %d`, escape.Text(e.String()), n, most)
		}
		if rules[e.Rule] == nil {
			rules[e.Rule] = Counts{}
		}
		rules[e.Rule][e] = n
	}
	for rule, entries := range rules {
		want[r.FileOf(rule)] = format(entries)
	}
	u, had := &Update{record: r}, map[string]File{}
	for _, f := range r.Files {
		had[f.Path] = f
		if want[f.Path] == nil {
			u.files = append(u.files, fix.File{Name: f.Path, Before: f.Data, Remove: true, ReadOnly: true})
		}
	}
	for _, path := range slices.Sorted(maps.Keys(want)) {
		// One that says the same in other words, such as with a comment, stays.
		f, ok := had[path]
		if !ok || f.conflict || !maps.Equal(entriesOf(r.Violations, f.Rule), rules[f.Rule]) {
			// Every later run would fail on a file that cannot be read, this command too.
			if _, err := parse(want[path]); err != nil {
				return nil, fmt.Errorf("%s: golyze could not read its new record back: %w", escape.Text(path), err)
			}
			u.files = append(u.files, fix.File{Name: path, Before: f.Data, After: want[path], ReadOnly: true})
		}
	}
	return u, nil
}

// entriesOf returns the numbers of a rule.
func entriesOf(c Counts, rule string) Counts {
	out := Counts{}
	for e, n := range c {
		if e.Rule == rule {
			out[e] = n
		}
	}
	return out
}

// Changes reports whether there is anything to write.
func (u *Update) Changes() bool { return len(u.files) > 0 }

// Files are what Write writes, for a command that writes them with other files
// and then calls Clean.
func (u *Update) Files() []fix.File { return u.files }

// Paths lists the files that it writes, without those that it only removes.
func (u *Update) Paths() []string {
	var out []string
	for _, f := range u.files {
		if !f.Remove {
			out = append(out, f.Name)
		}
	}
	return out
}

// Write changes the files of all updates, or of none. It fails when one is not
// as it was read. A file that came since is left alone.
func Write(updates ...*Update) error {
	// Each file is below the root of its module.
	var batch fix.Batch
	for _, u := range updates {
		if err := InPlace(u.record.root); err != nil {
			return printable(err)
		}
		batch.Files = append(batch.Files, u.files...)
	}
	if err := fix.WriteAll(batch); err != nil {
		return printable(err)
	}
	for _, u := range updates {
		u.Clean()
	}
	return nil
}

// Clean removes the directories that the removed files leave empty.
func (u *Update) Clean() {
	for _, f := range u.files {
		if f.Remove {
			u.record.removeEmpty(filepath.Dir(f.Name))
		}
	}
}

// removeEmpty removes a directory and those above it that are empty then, up to
// the one with everything that golyze commits.
func (r *Record) removeEmpty(dir string) {
	for ; dir != filepath.Join(r.root, dirName) && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}
}
