package fix

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// Batch is files to write together.
type Batch struct {
	Files []File
	// Top is a directory that has all of them. Without it, each file is below
	// the root of its module.
	Top string
	// InnerLinks allows a symbolic link above a file that does not leave Top or
	// the module.
	InnerLinks bool
}

// wrote is where a test changes files between the writes.
var wrote = func() {}

// LeftError says that a write failed, and that not all of it could be taken back.
type LeftError struct {
	Files         []string // that are not as they were
	cause, failed error
}

func (e *LeftError) Error() string {
	return fmt.Sprintf("%v; not everything could be put back: %v", e.cause, e.failed)
}

func (e *LeftError) Unwrap() []error { return []error{e.cause, e.failed} }

// WriteAll writes all files of a batch, or leaves each as it was. It first makes
// sure that it can write all of them and that each is as File says. Each file is
// replaced as a whole by a rename: whatever stops golyze leaves none half
// written. A LeftError names the files that it could not put back.
func WriteAll(b Batch) (err error) {
	roots := map[string]*os.Root{}
	swept := map[string]bool{}
	var ready, replaced []*replacement
	var made []func()
	defer func() {
		for _, r := range ready {
			r.discard()
		}
		if err != nil {
			var left []string
			var failed []error
			for _, r := range slices.Backward(replaced) {
				if undo := r.putBack(); undo != nil {
					left = append(left, r.file.Name)
					failed = append(failed, named(r.file.Name, undo))
				}
			}
			for _, remove := range slices.Backward(made) {
				remove()
			}
			if left != nil {
				slices.Reverse(left)
				err = &LeftError{left, err, errors.Join(failed...)}
			}
		}
		for _, root := range roots {
			err = errors.Join(err, root.Close())
		}
	}()
	for _, f := range b.Files {
		top := b.Top
		if top == "" {
			if top = load.ModuleRoot(filepath.Dir(f.Name)); top == "" {
				return fmt.Errorf("%s is in no module", f.Name)
			}
		}
		rel, ok := pathname.Below(top, f.Name)
		if !ok {
			return fmt.Errorf("%s is outside %s", f.Name, top)
		}
		// A root follows no symbolic link that leaves it.
		root := roots[top]
		if root == nil {
			if root, err = os.OpenRoot(top); err != nil {
				return err
			}
			roots[top] = root
		}
		if !b.InnerLinks {
			if err := noLink(root, rel); err != nil {
				return named(f.Name, err)
			}
		}
		if dir := filepath.Dir(f.Name); !swept[dir] {
			swept[dir] = true
			removeLeft(root, filepath.Dir(rel))
		}
		var r *replacement
		switch {
		case f.Before == nil:
			dirs, err := makeDirs(root, filepath.Dir(rel))
			made = append(made, func() { removeEmpty(root, dirs) })
			if err != nil {
				return named(f.Name, err)
			}
			if r, err = create(root, rel, f, nil); err != nil {
				return named(f.Name, err)
			}
		// Replacing it with the same text would still break a hard link.
		case !f.Remove && bytes.Equal(f.Before, f.After):
			if _, err := unchanged(root, rel, f); err != nil {
				return named(f.Name, err)
			}
			continue
		default:
			if r, err = prepare(root, rel, f); err != nil {
				return named(f.Name, err)
			}
		}
		ready = append(ready, r)
	}
	for _, r := range ready {
		if err := r.replace(); err != nil {
			return named(r.file.Name, err)
		}
		replaced = append(replaced, r)
		wrote()
	}
	return nil
}

// noLink returns an error when a directory above a file is a symbolic link.
func noLink(root *os.Root, name string) error {
	dir := ""
	for part := range strings.SplitSeq(filepath.Dir(name), string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		fi, err := root.Lstat(dir)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err == nil && !fi.IsDir() {
			return fmt.Errorf("%s is no directory, and golyze writes through no symbolic link", filepath.Join(root.Name(), dir))
		}
	}
	return nil
}

// makeDirs makes a directory and those above it, and returns the ones it made, the
// deepest last.
func makeDirs(root *os.Root, dir string) ([]string, error) {
	var made []string
	at := ""
	for name := range strings.SplitSeq(dir, string(filepath.Separator)) {
		at = filepath.Join(at, name)
		if err := root.Mkdir(at, 0o755); err == nil {
			made = append(made, at)
		} else if !errors.Is(err, fs.ErrExist) {
			return made, err
		}
	}
	return made, nil
}

// removeEmpty removes the directories that are empty, the deepest first. One
// that something else was put into stays.
func removeEmpty(root *os.Root, dirs []string) {
	for _, dir := range slices.Backward(dirs) {
		_ = root.Remove(dir)
	}
}
