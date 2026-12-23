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
	was        fs.FileInfo // the file when its text was compared
}

// replace renames the new file over the old one, unless someone saved that
// since: preparing the other files can take a while.
func (r *replacement) replace() error {
	fi, err := r.root.Lstat(r.name)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, r.was) || fi.Size() != r.was.Size() || !fi.ModTime().Equal(r.was.ModTime()) {
		return fmt.Errorf("%s changed while golyze ran; run it again", r.name)
	}
	return r.root.Rename(r.temp, r.name)
}

// discard removes the new file when it did not take the place of the old one.
func (r *replacement) discard() {
	if r.temp != "" {
		_ = r.root.Remove(r.temp)
	}
}

func prepare(f File, roots map[string]*os.Root) (_ *replacement, err error) {
	module, ok := moduleDir(f.Name)
	if !ok {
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
	r := &replacement{root: root, name: rel}
	defer func() {
		if err != nil {
			r.discard()
		}
	}()
	fi, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is no regular file", f.Name)
	}
	// Opened to write, because a rename also replaces a read-only file.
	old, err := root.OpenFile(rel, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	r.was, err = old.Stat()
	var text []byte
	if err == nil {
		text, err = io.ReadAll(old)
	}
	if err = errors.Join(err, old.Close()); err != nil {
		return nil, err
	}
	if !bytes.Equal(text, f.Before) {
		return nil, fmt.Errorf("%s changed while golyze ran; run it again", f.Name)
	}
	// go and golyze skip names that start with a dot.
	name := filepath.Join(filepath.Dir(rel), ".golyze-fix-"+rand.Text())
	temp, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	r.temp = name
	_, err = temp.Write(f.After)
	return r, errors.Join(err, temp.Chmod(fi.Mode().Perm()), temp.Close())
}

// moduleDir returns the directory of the module that a file is in.
func moduleDir(file string) (string, bool) {
	for dir := filepath.Dir(file); ; dir = filepath.Dir(dir) {
		if fi, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !fi.IsDir() {
			return dir, true
		}
		if filepath.Dir(dir) == dir {
			return "", false
		}
	}
}
