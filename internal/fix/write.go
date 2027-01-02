package fix

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/golyze/golyze/internal/lazyregexp"
)

// tempName returns a name for a file that is renamed into place, which tempNames
// matches. go and golyze skip names that start with a dot.
func tempName() string { return ".golyze-fix-" + rand.Text() }

var tempNames = lazyregexp.New(`^\.golyze-fix-[A-Z2-7]{26}$`)

// leftAfter is how old such a file is that no golyze still needs.
const leftAfter = time.Hour

// ExistsError says that something has the name of a new file.
type ExistsError struct{ Name string }

func (e *ExistsError) Error() string { return e.Name + " exists already" }

// replacement is a file with its new text next to it, or without one to remove it.
type replacement struct {
	root       *os.Root
	file       File
	name, temp string
	was        fs.FileInfo // the file when its text was compared, nil for a new one
}

// replace puts the new file in the place of the old one, unless someone saved
// that since: preparing the other files can take a while.
func (r *replacement) replace() error {
	if r.was == nil {
		return r.add()
	}
	if err := r.as(); err != nil {
		return err
	}
	if r.temp == "" {
		return r.root.Remove(r.name)
	}
	if err := r.root.Rename(r.temp, r.name); err != nil {
		return err
	}
	r.temp = ""
	return nil
}

// add gives the new file its name, which nothing else may have by then. A link
// does that in one step, while a rename takes the place of what is there.
func (r *replacement) add() error {
	err := r.root.Link(r.temp, r.name)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return &ExistsError{filepath.Join(r.root.Name(), r.name)}
	}
	// A file system without hard links, such as exFAT.
	if err := free(r.root, r.name); err != nil {
		return err
	}
	return r.root.Rename(r.temp, r.name)
}

// putBack undoes what replace did.
func (r *replacement) putBack() error {
	f := r.file
	if f.Before == nil {
		// Someone can have saved it since.
		if _, err := unchanged(r.root, r.name, File{Name: f.Name, Before: f.After, ReadOnly: true}); err != nil {
			return err
		}
		return r.root.Remove(r.name)
	}
	var back *replacement
	var err error
	if f.Remove {
		back, err = create(r.root, r.name, File{Name: f.Name, After: f.Before}, r.was)
	} else {
		back, err = prepare(r.root, r.name, File{Name: f.Name, Before: f.After, After: f.Before, ReadOnly: f.ReadOnly})
	}
	if err != nil {
		return err
	}
	defer back.discard()
	return back.replace()
}

// free returns an error when there is something with a name.
func free(root *os.Root, name string) error {
	_, err := root.Lstat(name)
	if err == nil {
		return &ExistsError{filepath.Join(root.Name(), name)}
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// as returns an error when the file is not the one that was read.
func (r *replacement) as() error {
	fi, err := r.root.Lstat(r.name)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, r.was) || fi.Size() != r.was.Size() || !fi.ModTime().Equal(r.was.ModTime()) {
		return fmt.Errorf("%s changed while golyze ran; run it again", r.file.Name)
	}
	return nil
}

// discard removes the new file when it did not take the place of the old one.
func (r *replacement) discard() {
	if r.temp != "" {
		_ = r.root.Remove(r.temp)
	}
}

// create writes a new file next to where it goes. keep has the mode that it
// gets, and is nil for one that never was.
func create(root *os.Root, rel string, f File, keep fs.FileInfo) (*replacement, error) {
	if err := free(root, rel); err != nil {
		return nil, err
	}
	r := &replacement{root: root, file: f, name: rel}
	if err := r.write(f.After, keep); err != nil {
		r.discard()
		return nil, err
	}
	return r, nil
}

// prepare writes the new text next to a file, by its name in root.
func prepare(root *os.Root, rel string, f File) (_ *replacement, err error) {
	r := &replacement{root: root, file: f, name: rel}
	defer func() {
		if err != nil {
			r.discard()
		}
	}()
	if r.was, err = unchanged(root, rel, f); err != nil {
		return nil, err
	}
	if f.Remove {
		return r, nil
	}
	return r, r.write(f.After, r.was)
}

// unchanged returns a file that golyze can write and that still has its text.
func unchanged(root *os.Root, rel string, file File) (fs.FileInfo, error) {
	fi, err := root.Lstat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		// Without the path, which is the one below the root.
		return nil, fmt.Errorf("%s changed while golyze ran; run it again: %w", file.Name, errors.Unwrap(err))
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no regular file", file.Name)
	}
	// Opened to write, because a rename also replaces a read-only file.
	flag := os.O_RDWR
	if file.ReadOnly {
		flag = os.O_RDONLY
	}
	f, err := root.OpenFile(rel, flag, 0)
	if err != nil {
		return nil, err
	}
	was, err := f.Stat()
	var now []byte
	if err == nil {
		now, err = io.ReadAll(f)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if !bytes.Equal(now, file.Before) {
		return nil, fmt.Errorf("%s changed while golyze ran; run it again", file.Name)
	}
	return was, nil
}

// write writes the file that takes the name. Without keep it has the mode of any
// new file, which the umask narrows.
func (r *replacement) write(text []byte, keep fs.FileInfo) error {
	name := filepath.Join(filepath.Dir(r.name), tempName())
	perm := fs.FileMode(0o644)
	if keep != nil {
		perm = 0o600
	}
	temp, err := r.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	r.temp = name
	_, err = temp.Write(text)
	if keep != nil {
		err = errors.Join(err, temp.Chmod(keep.Mode().Perm()))
	}
	return errors.Join(err, temp.Close())
}

// removeLeft removes what a golyze that was killed while it wrote left in a directory.
// The files of one that still writes are far younger: without one of them, it would put
// everything back and fail.
func removeLeft(root *os.Root, dir string) {
	d, err := root.Open(dir)
	if err != nil {
		return
	}
	entries, _ := d.ReadDir(-1)
	_ = d.Close()
	for _, e := range entries {
		if !tempNames.Get().MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > leftAfter {
			_ = root.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// named returns an error of a system call with the name that the user has for
// the file, in place of that of a temporary file or of one below a root.
func named(name string, err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return &fs.PathError{Op: "write", Path: name, Err: e.Err}
	}
	if e, ok := errors.AsType[*os.LinkError](err); ok {
		return &fs.PathError{Op: "write", Path: name, Err: e.Err}
	}
	return err
}
