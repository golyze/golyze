package engine

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// unimportable returns a usage error for the targets that name a directory
// whose package go cannot import, such as "./a b", or a Go file in one. go lists
// no files of such a package, so the run would look clean. A pattern above the
// directory, such as ./..., keeps its result, and the outcome names the
// directory. skipped tells that the run passed over such a target, for a file
// that the build leaves out or as its options say, so that no later run takes
// its result, which does not depend on the files of the directory.
func (t *targets) unimportable(o Options, builds *buildOf, lo load.Options, g *load.Graph) (skipped bool, err error) {
	patterns, loaded := t.whole, t.patterns
	if len(o.Patterns) == 0 {
		patterns, loaded = []string{"./..."}, []string{"./..."}
	}
	var failed []*load.Package
	for _, p := range g.Packages {
		if p.Target && p.Dir == "" && len(p.Errors) > 0 {
			failed = append(failed, p)
		}
	}
	// Outside Windows too, go takes a backslash in a target for a slash, so it
	// looks for another directory, which can be there.
	backslash := func(pattern string) bool { return strings.Contains(pattern, `\`) }
	if len(failed) == 0 && !slices.ContainsFunc(loaded, backslash) {
		return false, nil
	}
	in := newListingInputs(g, lo)
	reason := func(pattern string) string {
		name := in.importPattern(pattern)
		if name == "" {
			return ""
		}
		err := importable(name)
		if err == nil {
			return ""
		}
		if backslash(name) {
			return err.Error()
		}
		matches := patternRegexp(name)
		for _, p := range failed {
			if matches.MatchString(p.ID) {
				return strings.Join(p.Errors, "; ")
			}
		}
		return ""
	}
	skipped = slices.ContainsFunc(loaded, func(p string) bool { return reason(p) != "" })
	if !skipped || o.SkipUnread {
		return skipped, nil
	}
	if o.Within != nil {
		t = o.Within.t
		patterns = t.whole
	}
	var msgs []string
	seen := map[string]bool{}
	add := func(pattern, arg string) {
		if r := reason(pattern); r != "" && !seen[pattern] {
			seen[pattern] = true
			msgs = append(msgs, arg+" matches no packages: "+r)
		}
	}
	for _, p := range patterns {
		arg := t.words[p]
		if arg == "" {
			arg = p
		}
		add(p, arg)
	}
	for _, f := range t.files {
		if !builds.leavesOut(f.path) {
			add(dirPattern(o.Dir, f.dir), f.arg)
		}
	}
	if len(msgs) > 0 {
		return false, &UsageError{Err: errors.New(strings.Join(msgs, "\n"))}
	}
	return skipped, nil
}

// importPattern returns the import paths that a pattern of directories stands
// for, "" for one outside the main modules, and any other pattern as it is.
func (in *listingInputs) importPattern(pattern string) string {
	if !isDirPattern(pattern) {
		return pattern
	}
	if !filepath.IsAbs(pattern) {
		pattern = filepath.Join(in.Dir, pattern)
	}
	root := in.mainModuleOf(startOf(pattern))
	for _, m := range in.Modules {
		if rel, err := filepath.Rel(root, pattern); m.Main && m.Dir == root && err == nil {
			return path.Join(m.Path, filepath.ToSlash(rel))
		}
	}
	return ""
}

// buildOf tells what a run would lint in a directory that go lists no files of.
type buildOf struct {
	dir  string
	l    *config.Lookup
	env  func() map[string]string // of load.Graph.GoEnv
	tags []string
}

// leavesOut reports whether the build has no file of that name, or the
// configuration ignores it as a test, which go then does not list.
func (b *buildOf) leavesOut(file string) bool {
	if fi, err := os.Stat(file); err == nil && load.Endless(fi) {
		return true
	}
	if strings.HasSuffix(file, "_test.go") {
		if c, err := b.l.In(filepath.Dir(file)); err == nil && c.IgnoresTestsIn(filepath.Dir(file)) {
			return true
		}
	}
	return load.LeavesOut(b.env(), b.tags, file)
}

// lints reports whether there is a file to lint in dir.
func (b *buildOf) lints(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		file := filepath.Join(dir, e.Name())
		if e.IsDir() || !strings.HasSuffix(file, ".go") {
			return false
		}
		reason, err := skipReason(b.dir, b.l, file)
		return err == nil && reason == "" && !b.leavesOut(file)
	})
}
