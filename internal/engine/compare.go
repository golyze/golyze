package engine

import (
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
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
	// work are the modules that workspaceTarget names, with symbolic links resolved,
	// once something asked for them.
	work map[string]bool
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

// BuildTags returns the build tags that all configurations of the targets set. It returns
// false when they differ, and when no Go file is in the targets.
func (t *Targets) BuildTags() ([]string, bool) {
	o, lookup := load.Options{Dir: t.o.Dir, Patterns: t.Patterns()}, t.o.lookup()
	if len(o.Patterns) == 0 {
		return nil, false
	}
	var mu sync.Mutex
	var tags []string
	found, same := false, true
	patternDirs(o, moduleAbove(o.Dir), func(dir string, entries []fs.DirEntry) {
		if !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() && strings.HasSuffix(e.Name(), ".go") }) {
			return
		}
		c, err := lookup.In(dir)
		mu.Lock()
		defer mu.Unlock()
		if err != nil || found && !SameTags(c.BuildTags(), tags) {
			same = false
			return
		}
		found, tags = true, c.BuildTags()
	})
	return tags, found && same
}

// Unlinted says why each named file is not linted, when no package is.
func (t *Targets) Unlinted() []report.Unlinted { return t.t.nothing() }

// Covers reports whether a run of the targets alone would report is, whose
// file must exist.
func (t *Targets) Covers(is report.Issue) (bool, error) {
	if len(t.o.Patterns) == 0 {
		return is.ReportedIn == "", nil
	}
	for dir := range strings.SplitSeq(is.ReportedIn, "\x00") {
		if dir == "" {
			continue
		}
		if ok, err := t.CoversPackage(dir); ok || err != nil {
			return false, err
		}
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
			if load.ModuleRoot(dir) == mod {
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

// NotLinted are the directories that the targets reach into and no run lints,
// where mains are the modules that are linted. Without targets, scope stands for them.
func (t *Targets) NotLinted(scope, mains []string) report.NotLinted {
	env := sync.OnceValue(func() map[string]string { return load.ReadGoEnv(load.Options{Dir: t.o.Dir}) })
	b := &buildOf{t.o.Dir, t.o.lookup(), env, t.Tags}
	if len(t.o.Patterns) == 0 {
		return unlintedDirs(b.dir, env(), scope, mains, b.lints)
	}
	return t.t.unlintedDirs(b, t.o, mains)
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

// CoversAllOf reports whether the targets name all packages of the module in root,
// also those that the build leaves out. It starts no go command.
func (t *Targets) CoversAllOf(root string) bool {
	patterns := t.t.whole
	if len(t.o.Patterns) == 0 {
		patterns = []string{"./..."}
	}
	root = t.realDir(root)
	some := filepath.Join(root, "\x00") // no pattern has the name
	return slices.ContainsFunc(patterns, func(p string) bool { return t.matches(p, root) && t.matches(p, some) })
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

// matches reports whether a package pattern matches a directory.
func (t *Targets) matches(pattern, dir string) bool {
	switch pattern {
	case "all":
		return true
	case workspaceTarget:
		return t.inWorkspace(dir)
	}
	name := filepath.ToSlash(dir)
	if isDirPattern(pattern) {
		if !filepath.IsAbs(pattern) {
			pattern = filepath.Join(t.realDir(t.o.Dir), pattern)
		}
		from := startOf(pattern)
		// As go has it, a directory pattern stops at another module.
		if mod := load.ModuleRoot(t.realDir(from)); mod != "" && load.ModuleRoot(dir) != mod {
			return false
		}
		// dir has no symbolic links, so the pattern must have none.
		pattern = filepath.ToSlash(t.realDir(from) + pattern[len(from):])
	} else {
		mod := load.ModuleRoot(dir)
		data, err := os.ReadFile(filepath.Join(mod, "go.mod"))
		rel, relErr := filepath.Rel(mod, dir)
		if mod == "" || err != nil || relErr != nil {
			return false
		}
		name = path.Join(modfile.ModulePath(data), filepath.ToSlash(rel))
	}
	return patternRegexp(pattern).MatchString(name)
}

// inWorkspace reports whether a directory is in a module that workspaceTarget names.
func (t *Targets) inWorkspace(dir string) bool {
	if t.work == nil {
		t.work = map[string]bool{}
		env := map[string]string{"GOWORK": load.WorkFile(t.o.Dir)}
		if module := load.ModuleRoot(t.o.Dir); module != "" {
			env["GOMOD"] = filepath.Join(module, "go.mod")
		}
		for _, m := range load.ReadModuleInputs(load.Options{Dir: t.o.Dir}, env).Modules {
			if m.Main {
				t.work[t.realDir(m.Dir)] = true
			}
		}
	}
	mod := load.ModuleRoot(dir)
	return mod != "" && t.work[t.realDir(mod)]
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

// ReadsAssembly reports whether a rule of those that has accepts is on for an assembly
// file and reads the assembly of a build. govet/buildtag and govet/directive read files
// that the build leaves out too, so no other build finds more with them.
func (t *Targets) ReadsAssembly(name string, has func(rule string) bool) bool {
	c, err := t.o.lookup().In(filepath.Dir(name))
	return err == nil && slices.ContainsFunc(c.Enabled(), func(id string) bool {
		if !has(id) || c.LevelFor(id, name) <= config.Shadow {
			return false
		}
		chk, err := linters.Lookup(id)
		return err != nil || reportsInAssembly(chk) && id != "govet/buildtag" && id != "govet/directive"
	})
}

// Lints reports whether a run checks the Go file name of the module, were it
// part of the build. linted says that the run lints the package in its directory, as it
// can also where `./...` skips it. One that is only loaded, for an import, does not
// count: a package in vendor is linted in no build.
func (t *Targets) Lints(module, name string, linted bool) bool {
	l := t.o.lookup()
	reason, err := skipReason(t.o.Dir, l, name)
	if err != nil || reason != "" {
		return false
	}
	if c, _ := l.In(filepath.Dir(name)); c.IgnoresTestsIn(filepath.Dir(name)) && strings.HasSuffix(name, "_test.go") {
		return false
	}
	rel, err := filepath.Rel(module, filepath.Dir(name))
	if err != nil || !linted && load.IgnoredByGoMod(module, filepath.Dir(name)) {
		return false
	}
	return linted || !leftOutByGo(rel)
}
