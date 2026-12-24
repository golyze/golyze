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

	"github.com/golyze/golyze/internal/load"
)

// Write writes the text after the fixes to the files. It first makes sure that
// it can write all of them and that each still has the text the fixes are for,
// so that a problem with one leaves all as they are. Each file is replaced as
// a whole by a rename: whatever stops golyze leaves none half written.
func Write(files []File) (err error) {
	var ready []*replacement
	roots := map[string]*os.Root{} // by the directory of the module
	defer func() {
		for _, r := range ready {
			r.discard()
		}
		for _, root := range roots {
			err = errors.Join(err, root.Close())
		}
	}()
	for _, f := range files {
		r, err := prepare(f, roots)
		if err != nil {
			return fmt.Errorf("no file was changed: %w", err)
		}
		ready = append(ready, r)
	}
	for i, r := range ready {
		if err := r.replace(); err != nil {
			return fmt.Errorf("%d of %d files were changed: %w", i, len(ready), err)
		}
		r.temp = ""
	}
	return nil
}

// replacement is a file with its new text next to it.
type replacement struct {
	root       *os.Root
	name, temp string
	was        fs.FileInfo // the file when its text was compared, nil for a new one
}

// replace renames the new file over the old one, unless someone saved that
// since: preparing the other files can take a while.
func (r *replacement) replace() error {
	if r.was == nil {
		if _, err := r.root.Lstat(r.name); !errors.Is(err, fs.ErrNotExist) {
			return errors.Join(fmt.Errorf("%s exists already", r.name), err)
		}
	} else if err := as(r.root, r.name, r.was); err != nil {
		return err
	}
	return r.root.Rename(r.temp, r.name)
}

// as returns an error when a file is not the one that was read.
func as(root *os.Root, name string, was fs.FileInfo) error {
	fi, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, was) || fi.Size() != was.Size() || !fi.ModTime().Equal(was.ModTime()) {
		return fmt.Errorf("%s changed while golyze ran; run it again", name)
	}
	return nil
}

// discard removes the new file when it did not take the place of the old one.
func (r *replacement) discard() {
	if r.temp != "" {
		_ = r.root.Remove(r.temp)
	}
}

func prepare(f File, roots map[string]*os.Root) (*replacement, error) {
	module := load.ModuleRoot(filepath.Dir(f.Name))
	if module == "" {
		return nil, fmt.Errorf("%s is in no module", f.Name)
	}
	rel, err := filepath.Rel(module, f.Name)
	if err != nil {
		return nil, err
	}
	// A root follows no symbolic link that leaves it.
	root := roots[module]
	if root == nil {
		if root, err = os.OpenRoot(module); err != nil {
			return nil, err
		}
		roots[module] = root
	}
	return prepareIn(root, rel, f)
}

// prepareIn writes the new text next to a file, by its name in root.
func prepareIn(root *os.Root, rel string, f File) (_ *replacement, err error) {
	r := &replacement{root: root, name: rel}
	defer func() {
		if err != nil {
			r.discard()
		}
	}()
	if r.was, err = unchanged(root, rel, f.Name, f.Before); err != nil {
		return nil, err
	}
	return r, r.write(f.After, r.was.Mode().Perm())
}

// unchanged returns a file that golyze can write and that still has a text.
func unchanged(root *os.Root, rel, name string, text []byte) (fs.FileInfo, error) {
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no regular file", name)
	}
	// Opened to write, because a rename also replaces a read-only file.
	f, err := root.OpenFile(rel, os.O_RDWR, 0)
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
	if !bytes.Equal(now, text) {
		return nil, fmt.Errorf("%s changed while golyze ran; run it again", name)
	}
	return was, nil
}

// write writes the file that takes the place of the old one.
func (r *replacement) write(text []byte, perm fs.FileMode) error {
	// go and golyze skip names that start with a dot.
	name := filepath.Join(filepath.Dir(r.name), ".golyze-fix-"+rand.Text())
	temp, err := r.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	r.temp = name
	_, err = temp.Write(text)
	return errors.Join(err, temp.Chmod(perm), temp.Close())
}
