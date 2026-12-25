package rulemod

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Write puts a change into the module in dir, all of its files or none. It
// follows no symbolic link out of top, which dir is below. It writes over no
// file that is not as the change found it.
func Write(top, dir string, c *Change) (err error) {
	base, err := filepath.Rel(top, dir)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	path := func(name string) string { return filepath.Join(base, filepath.FromSlash(name)) }
	files, before := c.Files, c.before
	for name := range files {
		b, err := root.ReadFile(path(name))
		old, existed := before[name]
		there := filepath.Join(dir, filepath.FromSlash(name))
		switch {
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return err
		case err == nil && !existed:
			return &ErrTaken{there}
		case existed && (err != nil || !bytes.Equal(b, old)):
			return fmt.Errorf("%s changed in the meantime, so nothing was written: run the command again", there)
		}
	}
	var done []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		done = append(done, name)
		err := root.MkdirAll(filepath.Dir(path(name)), 0o755)
		if err == nil {
			err = root.WriteFile(path(name), files[name], 0o644)
		}
		if err == nil {
			continue
		}
		for _, name := range done {
			var undo error
			if old, ok := before[name]; ok {
				undo = root.WriteFile(path(name), old, 0o644)
			} else if undo = root.Remove(path(name)); errors.Is(undo, fs.ErrNotExist) {
				undo = nil
			}
			if undo != nil {
				err = errors.Join(err, fmt.Errorf("cannot restore it: %w", undo))
			}
		}
		return err
	}
	return nil
}
