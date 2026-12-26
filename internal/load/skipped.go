package load

import (
	"fmt"
	gobuild "go/build"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// walkPattern calls add with each directory below start that a pattern such as
// start/... covers, start included. ignored is the go.mod of its module.
func walkPattern(start string, ignored func(dir string) bool, add func(dir string)) error {
	return filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if ignored(p) || p != start && (SkippedDir(d.Name()) || IsModuleRoot(p)) {
			return filepath.SkipDir
		}
		add(p)
		return nil
	})
}

// skippedStart returns the directory of a wildcard such as ./testdata/... that
// go list matches nothing for, because it applies the rule that leaves out
// testdata, "_" and "." directories to the one the pattern starts in too.
func skippedStart(pattern string) (string, bool) {
	dir, ok := strings.CutSuffix(pattern, "/...")
	if !ok || !gobuild.IsLocalImport(dir) && !filepath.IsAbs(dir) || strings.Contains(dir, "...") {
		return "", false
	}
	// go walks a vendor directory that a pattern names.
	name := filepath.Base(filepath.Clean(dir))
	return dir, name != "." && name != ".." && name != "vendor" && SkippedDir(name)
}

// expandSkipped replaces each pattern that skippedStart reports with the
// directories of the packages that golyze's own lister takes it to hold. A
// pattern without any stays, for go to say that it matched nothing.
func expandSkipped(o Options) ([]string, error) {
	if !slices.ContainsFunc(o.Patterns, func(p string) bool { _, ok := skippedStart(p); return ok }) {
		return o.Patterns, nil
	}
	cwd, err := goCwd(o)
	if err != nil {
		return nil, err
	}
	modules := ReadModuleInputs(o, ReadGoEnv(o)).Modules
	var out []string
	for _, pattern := range o.Patterns {
		dirs, err := skippedDirs(o, cwd, pattern, modules)
		if err != nil {
			return nil, err
		}
		if len(dirs) == 0 {
			dirs = []string{pattern}
		}
		out = append(out, dirs...)
	}
	return out, nil
}

// skippedDirs returns the package directories of a pattern that skippedStart
// reports, and none for one of another module, which go refuses as a whole.
func skippedDirs(o Options, cwd, pattern string, modules []LocalModule) ([]string, error) {
	start, ok := skippedStart(pattern)
	if !ok {
		return nil, nil
	}
	if !filepath.IsAbs(start) {
		start = filepath.Join(cwd, start)
	}
	// go takes the ignore directives of the last main module whose tree
	// holds the pattern's directory.
	var root string
	var own bool
	nearest := ModuleRoot(start)
	for _, m := range modules {
		if !m.Main {
			continue
		}
		if within(start, m.Dir) {
			root = m.Dir
		}
		own = own || sameDir(m.Dir, nearest)
	}
	if root == "" || !own || !isDir(start) {
		return nil, nil
	}
	var walked []string
	if err := walkPattern(start, Ignores(root), func(d string) { walked = append(walked, d) }); err != nil {
		return nil, fmt.Errorf("%s: %w", pattern, err)
	}
	if len(walked) == 0 {
		return nil, nil
	}
	o.Patterns = walked
	return listedDirs(o, true)
}

func sameDir(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}
