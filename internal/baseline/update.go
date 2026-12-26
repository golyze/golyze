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

// Update is what the files of a record become with other numbers: all of them, or
// none.
type Update struct {
	record  *Record
	changes []change
}

// change is what a file gets instead of its content; nil is no file.
type change struct {
	path     string
	old, new []byte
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
		want[r.fileOf(rule)] = format(entries)
	}
	u, had := &Update{record: r}, map[string]File{}
	for _, f := range r.Files {
		had[f.Path] = f
		if want[f.Path] == nil {
			u.changes = append(u.changes, change{path: f.Path, old: f.Data})
		}
	}
	for _, path := range slices.Sorted(maps.Keys(want)) {
		// One that says the same in other words, such as with a comment, stays.
		f, ok := had[path]
		if !ok || !maps.Equal(entriesOf(r.Violations, f.Rule), rules[f.Rule]) {
			u.changes = append(u.changes, change{path, f.Data, want[path]})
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
func (u *Update) Changes() bool { return len(u.changes) > 0 }

// Paths lists the files that it writes, without those that it only removes.
func (u *Update) Paths() []string {
	var out []string
	for _, ch := range u.changes {
		if ch.new != nil {
			out = append(out, ch.path)
		}
	}
	return out
}

// Undo puts back what Write changed.
func (u *Update) Undo() error {
	var errs []error
	for _, ch := range u.changes {
		errs = append(errs, ch.undo())
		if ch.old == nil {
			u.record.removeEmpty(filepath.Dir(ch.path))
		}
	}
	return errors.Join(errs...)
}

// Write changes the files, all of them or none. It fails when one is not as it
// was read. A file that came since is left alone.
func (u *Update) Write() (err error) {
	defer func() {
		if err != nil {
			err = printable(err)
		}
	}()
	if err := InPlace(u.record.root); err != nil {
		return err
	}
	for _, ch := range u.changes {
		data, err := os.ReadFile(ch.path)
		if err != nil && (ch.old != nil || !errors.Is(err, fs.ErrNotExist)) {
			return err
		}
		if !bytes.Equal(data, ch.old) || err == nil && ch.old == nil {
			return fmt.Errorf("%s changed while golyze was working; run it again", ch.path)
		}
	}
	// What can fail for want of space or rights comes first.
	for _, ch := range u.changes {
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
			for _, ch := range u.changes[:done] {
				err = errors.Join(err, ch.undo())
			}
		}
	}()
	for _, ch := range u.changes {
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
	for _, ch := range u.changes {
		if ch.new == nil {
			u.record.removeEmpty(filepath.Dir(ch.path))
		}
	}
	return nil
}

func staged(path string) string {
	return filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".new")
}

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
	if err := os.MkdirAll(filepath.Dir(ch.path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(ch.path, ch.old, 0o644)
}

// removeEmpty removes a directory and those above it that are empty then, up to
// the one with everything that golyze commits.
func (r *Record) removeEmpty(dir string) {
	for ; dir != filepath.Join(r.root, dirName) && os.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}
}
