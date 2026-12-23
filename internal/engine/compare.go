package engine

import (
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// Targets is what the arguments of a run name, for a caller that lints more
// than that and reports only what the arguments cover.
type Targets struct {
	o Options
	t *targets
	// dirs are the directories of the packages that the patterns match, with
	// symbolic links resolved.
	dirs map[string]bool
	real map[string]string // directory → without symbolic links
	// joined are directories, without symbolic links, whose go.mod does not count.
	joined []string
	// Tags are the build tags of the run; see Result.Tags.
	Tags []string
}

// ResolveTargets reads o.Patterns.
func ResolveTargets(o Options) (*Targets, error) {
	t, err := resolveTargets(o.Dir, o.lookup(), o.Patterns)
	return &Targets{o: o, t: t, real: map[string]string{}}, err
}

// Patterns are the package patterns to load for the targets; none when there
// are no arguments, or only files that are never linted.
func (t *Targets) Patterns() []string { return t.t.patterns }

// Joining returns the targets as they would be if these directories had no go.mod.
func (t *Targets) Joining(dirs []string) *Targets {
	out := *t
	out.joined = nil
	for _, dir := range dirs {
		out.joined = append(out.joined, t.realDir(dir))
	}
	return &out
}

// Covers reports whether a run of the targets alone would report is, whose
// file must exist.
func (t *Targets) Covers(is report.Issue) (bool, error) {
	if len(t.o.Patterns) == 0 {
		return true, nil
	}
	name := is.Pos.Filename
	if t.t.isNamed(name) {
		return true, nil
	}
	if t.dirs == nil {
		t.dirs = map[string]bool{}
		if len(t.t.whole) > 0 {
			dirs, err := load.Dirs(load.Options{Dir: t.o.Dir, Patterns: t.t.whole, Tags: t.Tags})
			if err != nil {
				return false, err
			}
			for _, d := range dirs {
				t.dirs[t.realDir(d)] = true
			}
		}
	}
	// Every package of a module reports on its go.mod.
	if filepath.Base(name) == "go.mod" {
		mod := t.realDir(filepath.Dir(name))
		for dir := range t.dirs {
			if moduleDir(dir) == mod {
				return true, nil
			}
		}
		return false, nil
	}
	dir := t.realDir(filepath.Dir(name))
	if t.dirs[dir] {
		return true, nil
	}
	// An error elsewhere in a named file's package keeps the file from being
	// checked.
	if is.Linter == "typecheck" {
		for _, f := range t.t.files {
			if t.realDir(f.dir) == dir {
				return true, nil
			}
		}
	}
	return false, nil
}

func (t *Targets) realDir(dir string) string {
	r, ok := t.real[dir]
	if !ok {
		var err error
		if r, err = filepath.EvalSymlinks(dir); err != nil {
			r = filepath.Clean(dir)
		}
		t.real[dir] = r
	}
	return r
}

// moduleDir returns the nearest directory with a go.mod, from dir upwards, that
// is none of joined.
func moduleDir(dir string, joined ...string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !slices.Contains(joined, dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// CoversPackage reports whether a run of the targets alone would check the
// package in dir.
func (t *Targets) CoversPackage(dir string) (bool, error) {
	return t.Covers(report.Issue{Linter: "typecheck", Pos: token.Position{Filename: filepath.Join(dir, "_.go")}})
}

// CoversFile is Covers for a Go file that the build can leave out. go lists
// no directory that holds only such files, so the patterns are matched
// against its path too.
func (t *Targets) CoversFile(name string) (bool, error) {
	ok, err := t.Covers(report.Issue{Pos: token.Position{Filename: name}})
	if ok || err != nil {
		return ok, err
	}
	dir := t.realDir(filepath.Dir(name))
	return slices.ContainsFunc(t.t.whole, func(p string) bool { return t.matches(p, dir) }), nil
}

// matches reports whether a package pattern matches a directory.
func (t *Targets) matches(pattern, dir string) bool {
	if pattern == "all" {
		return true
	}
	name := filepath.ToSlash(dir)
	if filepath.IsAbs(pattern) || pattern == "." || pattern == ".." || strings.HasPrefix(pattern, "./") || strings.HasPrefix(pattern, "../") {
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(t.realDir(t.o.Dir), pattern)
		}
		from := pattern
		if i := strings.Index(pattern, "..."); i >= 0 {
			from = filepath.Dir(pattern[:i] + "x")
		}
		// As go has it, a directory pattern stops at another module.
		if mod := moduleDir(t.realDir(from), t.joined...); mod != "" && moduleDir(dir, t.joined...) != mod {
			return false
		}
		// dir has no symbolic links, so the pattern must have none.
		pattern = filepath.ToSlash(t.realDir(from) + pattern[len(from):])
	} else {
		mod := moduleDir(dir, t.joined...)
		data, err := os.ReadFile(filepath.Join(mod, "go.mod"))
		rel, relErr := filepath.Rel(mod, dir)
		if mod == "" || err != nil || relErr != nil {
			return false
		}
		name = path.Join(modfile.ModulePath(data), filepath.ToSlash(rel))
	}
	re := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\.\.\.`, ".*")
	if p, ok := strings.CutSuffix(re, "/.*"); ok {
		re = p + "(/.*)?"
	}
	return regexp.MustCompile("^" + re + "$").MatchString(name)
}

// Lints reports whether a run checks the Go file name of the module, were it
// part of the build. loaded says that the run listed it, as it can also a file
// that `./...` skips.
func (t *Targets) Lints(module, name string, loaded bool) bool {
	l := t.o.lookup()
	reason, err := skipReason(t.o.Dir, l, name)
	if err != nil || reason != "" {
		return false
	}
	if c, _ := l.In(filepath.Dir(name)); c.IgnoresTests() && strings.HasSuffix(name, "_test.go") {
		return false
	}
	rel, err := filepath.Rel(module, filepath.Dir(name))
	if err != nil || !loaded && load.IgnoredByGoMod(module, filepath.Dir(name)) {
		return false
	}
	return loaded || rel == "." || !slices.ContainsFunc(strings.Split(filepath.ToSlash(rel), "/"), func(d string) bool {
		return d == "testdata" || d == "vendor" || strings.HasPrefix(d, ".") || strings.HasPrefix(d, "_")
	})
}
