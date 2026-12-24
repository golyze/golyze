package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// TempPrefix starts the name of a directory for the temporary files of a check.
const TempPrefix = ".golyze-fix-"

// recordDir holds a repository's rules and records.
const recordDir = ".golyze"

// trustedDirs reads the directories that the client names as trusted.
func trustedDirs(options json.RawMessage) ([]string, error) {
	var o struct {
		Trusted []string `json:"trusted"`
	}
	if len(options) > 0 {
		if err := json.Unmarshal(options, &o); err != nil {
			return nil, errors.New(`the initializationOptions of golyze must be an object such as {"trusted": ["/path/to/repository"]}`)
		}
	}
	for _, dir := range o.Trusted {
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("trusted in the initializationOptions of golyze has %q, which is not an absolute path", dir)
		}
	}
	return o.Trusted, nil
}

// trusts returns where dir really is when that lies in one of the trusted
// directories. A symbolic link in a trusted one makes nothing trusted that lies
// elsewhere. A check has to run in the directory that this returns: by way of a
// link from elsewhere it would read the golyze.yaml and the rules from there.
func trusts(trusted []string, dir string) (string, bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	for _, t := range trusted {
		if t, err := filepath.EvalSymlinks(t); err == nil && within(t, real) {
			return real, true
		}
	}
	return "", false
}

// below reports whether no symbolic link leads to dir from root, which has none.
// The go command skips linked directories, but not one that has unsaved text: it
// would list the package there, with a golyze.yaml and rules that can lie
// outside of the trusted directories.
func below(root, dir string) bool {
	for ; dir != root; dir = filepath.Dir(dir) {
		if !within(root, dir) {
			return false
		}
		if info, err := os.Lstat(dir); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

// moved returns where a path below from is when from is to. Others stay.
func moved(path, from, to string) string {
	if rel, err := filepath.Rel(from, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join(to, rel)
	}
	return path
}

// within reports whether path is dir or lies below it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// configured reports whether a Go file of the module in root has a golyze.yaml in
// its directory or above.
func configured(root string) bool {
	lookup := config.Nearest(nil)
	found := false
	// With the slash, a root that is a symbolic link is walked too.
	top := root + string(filepath.Separator)
	_ = filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		switch name := d.Name(); {
		case path == top:
		case d.IsDir():
			// ./... has none of these either.
			if name[0] == '.' || name[0] == '_' || name == "testdata" || name == "vendor" || load.IsModuleRoot(path) {
				return fs.SkipDir
			}
		case strings.HasSuffix(name, ".go") && lookup.Path(filepath.Dir(path)) != "":
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// changes tells in which modules a change of a file on disk can change findings:
// in that of a Go file, and for what modules, configurations and rules are read
// from, in all above and below the directory it is about.
func changes(path string) (concerns func(module string) bool) {
	nowhere := func(string) bool { return false }
	// A check writes there itself, and the directory can be in the module.
	if strings.Contains(path, "/"+TempPrefix) {
		return nowhere
	}
	dir := filepath.Dir(path)
	about := ""
	switch filepath.Base(path) {
	case "go.mod", "go.work", config.FileName:
		about = dir
	}
	for at := dir; at != filepath.Dir(at); at = filepath.Dir(at) {
		if filepath.Base(at) == recordDir {
			about = filepath.Dir(at)
		}
	}
	switch {
	case about != "":
		return func(module string) bool { return within(about, module) || within(module, about) }
	case isGo(path):
		root := load.ModuleRoot(dir)
		// No package is in a hidden directory.
		if rel, err := filepath.Rel(root, path); err != nil || strings.Contains("/"+rel, "/.") {
			break
		}
		return func(module string) bool { return module == root }
	}
	return nowhere
}

func isGo(path string) bool { return strings.HasSuffix(path, ".go") }

// watched are the files whose changes on disk the client is asked to report.
var watched = []string{"**/*.go", "**/go.mod", "**/go.work", "**/" + config.FileName, "**/" + recordDir + "/**"}
