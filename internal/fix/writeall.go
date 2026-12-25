package fix

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// WriteAll writes files, all below top, or leaves everything as it
// was. A File without Before is a new one. It goes through no symbolic link.
func WriteAll(top string, files []File) (err error) {
	root, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	var ready []*replacement
	var done []func() error // take back what was done
	defer func() {
		for _, r := range ready {
			r.discard()
		}
		if err != nil {
			for _, undo := range slices.Backward(done) {
				if failed := undo(); failed != nil {
					err = fmt.Errorf("%w; not everything could be put back: %w", err, failed)
				}
			}
		}
		err = errors.Join(err, root.Close())
	}()
	below := func(name string) (string, error) {
		rel, err := filepath.Rel(top, name)
		if err != nil || !filepath.IsLocal(rel) {
			return "", fmt.Errorf("%s is outside %s", name, top)
		}
		return rel, noLink(root, rel)
	}
	for _, f := range files {
		rel, err := below(f.Name)
		if err != nil {
			return err
		}
		var r *replacement
		if f.Before == nil {
			made, err := makeDirs(root, filepath.Dir(rel))
			done = append(done, func() error { return removeAll(root, made) })
			if err != nil {
				return err
			}
			r, err = create(root, rel, f)
			if err != nil {
				return err
			}
		} else if r, err = prepareIn(root, rel, f); err != nil {
			return err
		}
		ready = append(ready, r)
	}
	for i, r := range ready {
		if err := r.replace(); err != nil {
			return err
		}
		r.temp = ""
		f := files[i]
		done = append(done, func() error {
			if f.Before == nil {
				return root.Remove(r.name)
			}
			back, err := prepareIn(root, r.name, File{f.Name, f.After, f.Before})
			if err != nil {
				return err
			}
			defer back.discard()
			if err := back.replace(); err != nil {
				return err
			}
			back.temp = ""
			return nil
		})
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

func removeAll(root *os.Root, dirs []string) error {
	for _, dir := range slices.Backward(dirs) {
		if err := root.Remove(dir); err != nil {
			return err
		}
	}
	return nil
}

func create(root *os.Root, rel string, f File) (*replacement, error) {
	r := &replacement{root: root, name: rel}
	if err := r.write(f.After, 0o644); err != nil {
		r.discard()
		return nil, err
	}
	return r, nil
}
