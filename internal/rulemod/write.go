package rulemod

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// Write puts the files of a change into the module in dir, all of them or
// none. It follows no symbolic link out of top, which dir is below. A file in
// fresh must not exist.
func Write(top, dir string, files Files, fresh ...string) (err error) {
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
	before := Files{}
	for name := range files {
		b, err := root.ReadFile(path(name))
		switch {
		case err == nil && slices.Contains(fresh, name):
			return &ErrTaken{filepath.Join(dir, filepath.FromSlash(name))}
		case err == nil:
			before[name] = b
		case !errors.Is(err, fs.ErrNotExist):
			return err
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
