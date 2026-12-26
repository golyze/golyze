package engine

import (
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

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

// Unlinted says why each named file is not linted, when no package is.
func (t *Targets) Unlinted() []report.Unlinted { return t.t.nothing() }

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
		if load.IsModuleRoot(dir) && !slices.Contains(joined, dir) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// NotLinted are the directories that the targets reach into and no run lints,
// where mains are the modules that are linted.
func (t *Targets) NotLinted(mains []string) report.NotLinted {
	env := sync.OnceValue(func() map[string]string { return load.ReadGoEnv(load.Options{Dir: t.o.Dir}) })
	return t.t.unlintedDirs(&buildOf{t.o.Dir, t.o.lookup(), env, t.Tags}, t.o.Patterns, mains)
}

// Checks reports whether a run of the targets alone would check a package in
// dir, where excluded are the files that the build leaves out: a named file
// that is one of them has nothing checked.
func (t *Targets) Checks(dir string, excluded []string) (bool, error) {
	ok, err := t.CoversPackage(dir)
	if !ok || err != nil || !t.t.narrowed || t.dirs[t.realDir(dir)] {
		return ok, err
	}
	return slices.ContainsFunc(t.t.files, func(f namedFile) bool {
		return t.realDir(f.dir) == t.realDir(dir) && !slices.ContainsFunc(excluded, func(name string) bool {
			info, err := os.Stat(name)
			return err == nil && os.SameFile(info, f.info)
		})
	}), nil
}

// notNamed is why a fix is left out that edits more than the command names.
const notNamed = "it edits a file that the command does not name"

// KeepFixes drops the fixes that change a file the targets do not cover.
func (t *Targets) KeepFixes(issues []report.Issue) error {
	for i := range issues {
		fix := issues[i].Fix()
		if fix == nil {
			continue
		}
		for _, e := range fix.Edits {
			ok, err := t.Covers(report.Issue{Pos: token.Position{Filename: e.File}})
			if err != nil {
				return err
			}
			if !ok {
				issues[i].LeaveOutFix(notNamed)
				break
			}
		}
	}
	return nil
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

// LooksInto reports whether the targets have a directory below the module, or one
// in it, as far as the names on the way tell: go skips some of those that it
// comes across, but not one that a pattern starts in or below.
func (t *Targets) LooksInto(module, dir string) bool {
	starts := []string{module}
	switch {
	case len(t.t.patterns) == 0: // also when only files were named that are never linted
		starts = append(starts, t.o.Dir)
	case !slices.ContainsFunc(t.t.whole, func(p string) bool { return !isDirPattern(p) }):
		starts = nil
	}
	for _, p := range t.t.whole {
		if isDirPattern(p) {
			if !filepath.IsAbs(p) {
				p = filepath.Join(t.o.Dir, p)
			}
			starts = append(starts, startOf(p))
		}
	}
	for _, f := range t.t.files {
		starts = append(starts, f.dir)
	}
	starts = append(starts, t.t.skipped...)
	dir = t.realDir(dir)
	return slices.ContainsFunc(starts, func(start string) bool {
		start = t.realDir(start)
		if rel, err := filepath.Rel(dir, start); err == nil && filepath.IsLocal(rel) {
			return true
		}
		rel, err := filepath.Rel(start, dir)
		return err == nil && filepath.IsLocal(rel) && !leftOutByGo(rel)
	})
}

// leftOutByGo reports whether go skips a directory, given by its path from where
// a pattern such as ./... starts.
func leftOutByGo(rel string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(rel), "/"), func(d string) bool {
		return d != "." && load.SkippedDir(d)
	})
}

// isDirPattern reports whether a package pattern names directories, and not
// import paths.
func isDirPattern(pattern string) bool {
	return filepath.IsAbs(pattern) || pattern == "." || pattern == ".." || strings.HasPrefix(pattern, "./") || strings.HasPrefix(pattern, "../")
}

// startOf returns the directory that a pattern of directories starts in.
func startOf(pattern string) string {
	if before, _, ok := strings.Cut(pattern, "..."); ok {
		return filepath.Dir(before + "x")
	}
	return pattern
}

// NamesUnlinted reports whether a file at or below dir was named that a run never
// lints, such as a go.mod, a golyze.yaml or what that one ignores.
func (t *Targets) NamesUnlinted(dir string) bool {
	dir = t.realDir(dir)
	return slices.ContainsFunc(t.t.skipped, func(d string) bool {
		rel, err := filepath.Rel(dir, t.realDir(d))
		return err == nil && filepath.IsLocal(rel)
	})
}

// matches reports whether a package pattern matches a directory.
func (t *Targets) matches(pattern, dir string) bool {
	if pattern == "all" {
		return true
	}
	name := filepath.ToSlash(dir)
	if isDirPattern(pattern) {
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(t.realDir(t.o.Dir), pattern)
		}
		from := startOf(pattern)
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
	return patternRegexp(pattern).MatchString(name)
}

// patternRegexp matches what go has a package pattern match.
func patternRegexp(pattern string) *regexp.Regexp {
	re := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\.\.\.`, ".*")
	if p, ok := strings.CutSuffix(re, "/.*"); ok {
		re = p + "(/.*)?"
	}
	// A path can hold bytes that are not UTF-8, which regexp refuses in an
	// expression and matches in a name as U+FFFD, as []rune turns them.
	return regexp.MustCompile("^" + string([]rune(re)) + "$")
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
	return loaded || !leftOutByGo(rel)
}
