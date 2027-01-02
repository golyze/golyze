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
	"strings"

	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/pathname"
)

// LinkedError says that files to change are symbolic links that lead out of the
// rule module.
type LinkedError struct {
	Dir   string // of the module
	Links []string
}

func (e *LinkedError) Error() string {
	return fmt.Sprintf("cannot write through a symbolic link that leads out of %s, and nothing was changed: put a copy of the file in place of %s", e.Dir, strings.Join(e.Links, ", "))
}

// Write puts a change into the module in dir, all of its files or none. dir can
// be a symbolic link that stays in top, which it is below. A file can be one that
// stays in dir: what it leads to elsewhere, such as the go.mod of the repository,
// is not part of the rules. Write writes over no file that is not as the change
// found it.
func Write(top, dir string, c *Change) error {
	b := fix.Batch{Top: top, InnerLinks: true}
	var out []string
	for _, name := range slices.Sorted(maps.Keys(c.Files)) {
		there := filepath.Join(dir, filepath.FromSlash(name))
		before, after := c.before[name], c.Files[name]
		path, inside, err := followed(top, dir, there)
		if err != nil {
			return err
		}
		if !inside {
			if before == nil || !bytes.Equal(before, after) {
				out = append(out, there)
			}
			continue
		}
		b.Files = append(b.Files, fix.File{Name: path, Before: before, After: after})
	}
	if len(out) > 0 {
		return &LinkedError{dir, out}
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
// written there and stays a link, and whether that is in dir.
func followed(top, dir, path string) (_ string, inside bool, err error) {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		// The write tells what is wrong with it.
		return path, true, nil
	}
	to, err := filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		// A link to nothing stays, and takes the name of a new file.
		return path, true, nil
	}
	if err != nil {
		return "", false, err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false, err
	}
	if _, ok := pathname.Below(realDir, to); !ok {
		return "", false, nil
	}
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", false, err
	}
	rel, err := filepath.Rel(realTop, to)
	return filepath.Join(top, rel), true, err
}
