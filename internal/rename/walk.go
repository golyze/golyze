package rename

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/pathname"
)

// Tree lists what of a repository can name a rule. The paths are absolute.
type Tree struct {
	// Go and YAML are regular files. Links are symbolic links to one, with the name
	// of either.
	Go, YAML, Links []string
	// Other are the other regular files that are small enough for a configuration,
	// which --config and `extends` take with any name.
	Other []string
	// Records are the directories with a baseline.
	Records []string
	// Judgments are the files that `golyze feedback` wrote.
	Judgments []string
}

const maxOther = 1 << 20

// Top returns the working tree of the git repository that dir is in.
func Top(dir string) (string, error) {
	for at := dir; ; at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return at, nil
		}
		if at == filepath.Dir(at) {
			return "", fmt.Errorf("%s is in no git repository, which is where golyze looks for the configurations and files with the rule", dir)
		}
	}
}

// foreign reports whether a directory below the top is that of another repository,
// or is copied from elsewhere.
func foreign(dir string) bool {
	switch filepath.Base(dir) {
	case ".git", "vendor", "node_modules":
		return true
	}
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// Within reports whether a file is one of the repository at top that Walk can list.
func Within(top, path string) bool {
	if !pathname.Within(top, path) {
		return false
	}
	for dir := filepath.Dir(path); dir != top; dir = filepath.Dir(dir) {
		if foreign(dir) {
			return false
		}
	}
	return true
}

// judgment reports whether a file is one of .golyze/feedback, which is no
// configuration.
func judgment(path string) bool {
	dir := filepath.Dir(path)
	return filepath.Base(dir) == "feedback" && filepath.Base(filepath.Dir(dir)) == ".golyze" && filepath.Ext(path) == ".yaml"
}

// Walk lists the files below top, also those that a build leaves out. It passes over
// other repositories, and what is copied from elsewhere.
func Walk(top string) (*Tree, error) {
	out := &Tree{}
	err := filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path == top {
				return nil
			}
			if foreign(path) {
				return fs.SkipDir
			}
			if filepath.Base(filepath.Dir(path)) == ".golyze" && (name == "approvals" || name == "baseline" || name == "config") {
				if dir := filepath.Dir(filepath.Dir(path)); !slices.Contains(out.Records, dir) {
					out.Records = append(out.Records, dir)
				}
				return fs.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(name)
		isGo, isYAML := ext == ".go", ext == ".yaml" || ext == ".yml"
		switch {
		case !isGo && !isYAML:
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() && fi.Size() <= maxOther {
				out.Other = append(out.Other, path)
			}
		case d.Type()&fs.ModeSymlink != 0:
			// An editor's lock is a link to nothing, and reading a pipe would not end.
			if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
				out.Links = append(out.Links, path)
			}
		case !d.Type().IsRegular():
		case judgment(path):
			out.Judgments = append(out.Judgments, path)
		case isGo:
			out.Go = append(out.Go, path)
		default:
			out.YAML = append(out.YAML, path)
		}
		return nil
	})
	return out, err
}
