package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// CheckRuleDirs returns why rules in dirs would be left out without a word: a
// directory that cannot be read looks like one without rules, and golyze reads no
// rule in YAML.
func CheckRuleDirs(dirs []string) error {
	// absent reports whether err says that there is no rule directory.
	absent := func(err error) bool { return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) }
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil && !absent(err) {
			return err
		}
		for _, e := range entries {
			if name := e.Name(); strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml") {
				return fmt.Errorf("%s: golyze reads no YAML files in %s: write the rule in Go, which `golyze rule new <name>` starts, and delete the file", filepath.Join(dir, name), filepath.Base(filepath.Dir(dir))+"/"+filepath.Base(dir))
			}
		}
		// A directory that can be listed but not searched hides the go.mod of the
		// rules.
		if _, err := os.Stat(dir + string(filepath.Separator) + "."); err != nil && !absent(err) {
			return &fs.PathError{Op: "open", Path: dir, Err: errors.Unwrap(err)}
		}
	}
	return nil
}
