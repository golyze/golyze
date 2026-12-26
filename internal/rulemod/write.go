package rulemod

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/fix"
)

// Write puts a change into the module in dir, all of its files or none. It
// follows no symbolic link out of top, which dir is below. It writes over no
// file that is not as the change found it.
func Write(top, dir string, c *Change) error {
	b := fix.Batch{Top: top, InnerLinks: true}
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		path, err := followed(top, filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		// Not nil, which would remove the file.
		b.Files = append(b.Files, fix.File{Name: path, Before: c.before[name], After: append([]byte{}, c.Files[name]...)})
	}
	err := fix.WriteAll(b)
	if _, left := errors.AsType[*fix.LeftError](err); left {
		return err
	}
	if there, ok := errors.AsType[*fix.ExistsError](err); ok {
		return &ErrTaken{there.Name}
	}
	return err
}

// followed returns where a file that is a symbolic link leads, so that it is
// written there and stays a link. One that leads out of top is an error.
func followed(top, path string) (_ string, err error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		// The write tells what is wrong with it.
		return path, nil
	}
	rel, err := filepath.Rel(top, path)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	// A link to nothing stays, and takes the name of a new file.
	if _, err := root.Stat(rel); errors.Is(err, fs.ErrNotExist) {
		return path, nil
	} else if err != nil {
		return "", err
	}
	to, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", err
	}
	rel, err = filepath.Rel(realTop, to)
	return filepath.Join(top, rel), err
}
