package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/lettercase"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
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
// link from elsewhere it would read the .golyze.yaml and the rules from there.
func trusts(trusted []string, dir string) (string, bool) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	for _, t := range trusted {
		if t, err := filepath.EvalSymlinks(t); err == nil && pathname.Within(t, real) {
			return real, true
		}
	}
	return "", false
}

// checkedAs returns the name that a check has for a directory that trusts returned:
// every golyze names its directory, and so its findings, as the disk does, where
// the client can have another letter case or Unicode form. moved leads there and
// back. The server itself compares directories by what trusts returns, since this
// lists each directory above: too slow for each edit and each event.
func checkedAs(real string) string { return lettercase.OnDisk(real) }

// below reports whether no symbolic link leads to dir from root, which has none.
// The go command skips linked directories, but not one that has unsaved text: it
// would list the package there, with a .golyze.yaml and rules that can lie
// outside of the trusted directories.
func below(root, dir string) bool {
	for ; dir != root; dir = filepath.Dir(dir) {
		if !pathname.Within(root, dir) {
			return false
		}
		if pathname.IsLink(dir) {
			return false
		}
	}
	return true
}

// spelled returns path with the names below its module as the disk has them:
// where case or the Unicode form does not count, an editor can open a file by
// other ones, which no package of the build has. Those of the module's directory and
// above stay, since trusted is compared with them, and checkedAs turns them into
// those of the disk.
func spelled(path string) string {
	root := load.ModuleRoot(filepath.Dir(path))
	rel, err := filepath.Rel(root, path)
	if root == "" || err != nil {
		return path
	}
	at := root
	for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
		at = filepath.Join(at, listedName(at, name))
	}
	return at
}

// listedName returns the name that dir lists for what name finds in it, which can
// differ in case or in Unicode form. A link keeps being one: it is not followed.
func listedName(dir, name string) string {
	found, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	entries, _ := os.ReadDir(dir)
	if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == name }) {
		return name
	}
	// Only the file system knows which names it takes for the same: a comparison
	// of the two here would miss some. Hard links are the same file too, so a
	// name that differs only in case goes before them.
	listed := name
	for _, e := range entries {
		if info, err := e.Info(); err == nil && os.SameFile(found, info) {
			if strings.EqualFold(e.Name(), name) {
				return e.Name()
			}
			listed = e.Name()
		}
	}
	return listed
}

// moved returns where a path below from is when from is to. Others stay.
func moved(path, from, to string) string {
	if rel, ok := pathname.Below(from, path); ok {
		return filepath.Join(to, rel)
	}
	return path
}

// configured reports whether a Go file of the module in root has a .golyze.yaml in
// its directory or above.
func configured(root string) bool {
	found := false
	eachConfigured(root, config.Nearest(nil), func(string) bool {
		found = true
		return false
	})
	return found
}

// eachConfigured calls yield with the .golyze.yaml of each Go file of the module in
// root that has one, until it returns false.
func eachConfigured(root string, lookup *config.Lookup, yield func(path string) bool) {
	_ = load.WalkListed(root, root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && isGo(path) {
			if file := lookup.Path(filepath.Dir(path)); file != "" && !yield(file) {
				return fs.SkipAll
			}
		}
		return nil
	})
}

// misnamed returns the files that look like the configuration of a Go file of the
// module in root and that golyze does not read because of their name.
func misnamed(root string) []string {
	seen := map[string]bool{}
	_ = load.WalkListed(root, root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && isGo(path) {
			seen[filepath.Dir(path)] = true
		}
		return nil
	})
	return config.Nearest(nil).Misnamed(slices.Collect(maps.Keys(seen)))
}

// configurations returns the configuration files that a check of the module in
// dir reads, and the directories of records and rules beside them, as they are
// now. It reads them itself, because no process may start for a module that is
// not trusted.
func configurations(dir string) (files, records map[string]bool) {
	files, records = map[string]bool{}, map[string]bool{}
	// A check runs there, so extends leads from there.
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return files, records
	}
	lookup := config.Nearest(nil)
	seen := map[string]bool{}
	add := func(path string) bool {
		if path != "" && !seen[path] {
			for _, file := range config.Chain(path, readFile) {
				seen[file] = true
				files[pathname.Resolved(file)] = true
				records[pathname.Resolved(filepath.Join(filepath.Dir(file), recordDir))] = true
			}
		}
		return true
	}
	// go.mod has one also without a Go file beside it.
	add(lookup.Path(root))
	eachConfigured(root, lookup, add)
	return files, records
}

// readers returns what tells whether a check of a module reads a file as a
// configuration, or beside one. It reads the configurations of a module once.
func readers() func(module, path string) bool {
	type read struct{ files, records map[string]bool }
	modules := map[string]read{}
	return func(module, path string) bool {
		r, ok := modules[module]
		if !ok {
			r.files, r.records = configurations(module)
			modules[module] = r
		}
		at := pathname.Resolved(path)
		if r.files[at] {
			return true
		}
		for ; at != filepath.Dir(at); at = filepath.Dir(at) {
			if r.records[at] {
				return true
			}
		}
		return false
	}
}

// changes tells in which modules a change of a file on disk can change findings:
// in that of a Go or assembly file, for what modules, configurations and rules are read
// from, in all above and below the directory it is about, and in those that
// reads says, which extends can lead anywhere.
func changes(path string, reads func(module, path string) bool) (concerns func(module string) bool) {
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
		// An event can name a file without the symbolic links of a module.
		about = pathname.Resolved(about)
		return func(module string) bool {
			at := pathname.Resolved(module)
			return pathname.Within(about, at) || pathname.Within(at, about) || reads(module, path)
		}
	case isCode(path):
		root := load.ModuleRoot(dir)
		// No package is in a hidden directory.
		if rel, err := filepath.Rel(root, path); err != nil || strings.Contains("/"+rel, "/.") {
			return nowhere
		}
		root = pathname.Resolved(root)
		return func(module string) bool { return pathname.Resolved(module) == root }
	}
	return func(module string) bool { return reads(module, path) }
}

func isGo(path string) bool { return strings.HasSuffix(path, ".go") }

// isCode reports whether a file is Go or assembly, which findings are in.
func isCode(path string) bool { return isGo(path) || report.IsAssembly(path) }
