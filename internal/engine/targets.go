package engine

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// UsageError is a target that names nothing to lint (exit code 2).
type UsageError struct {
	Err error
	// Patterns are the patterns that matched nothing.
	Patterns []string
}

func (e *UsageError) Error() string { return e.Err.Error() }

// targets is what a run was asked to lint. go loads a named file as a
// package of its own, where the names of its siblings are undefined, so the
// file's directory is loaded and the findings are narrowed to the file.
type targets struct {
	// patterns is what is loaded: the package patterns and the directories
	// of the named files.
	patterns []string
	// words has the argument that each of patterns stands for, as it was written.
	words map[string]string
	// whole holds the package patterns, whose findings are all reported.
	whole []string
	// files are the named Go and assembly files to report on.
	files []namedFile
	// unlinted are the named files that are never linted, with why.
	unlinted []report.Unlinted
	// narrowed is set when a file was named, even one that is skipped.
	narrowed bool

	// partial holds the packages loaded only for named files.
	partial map[*load.Package]bool
	named   map[string]bool // filename → whether it is a named file
}

type namedFile struct {
	arg, path, dir string
	info           fs.FileInfo
}

// resolveTargets splits the arguments of a run into package patterns and
// files.
func resolveTargets(dir string, l *config.Lookup, args []string) (*targets, error) {
	t := &targets{words: map[string]string{}, partial: map[*load.Package]bool{}, named: map[string]bool{}}
	var dirs []string
	for _, arg := range args {
		// Joined with dir, it would be the current directory.
		if arg == "" {
			return nil, &UsageError{Err: errors.New("an argument is empty (for the current directory, use .)")}
		}
		file := pathname.In(dir, arg)
		info, err := os.Stat(file)
		if err != nil || info.IsDir() {
			p := packagePattern(dir, arg)
			t.whole = append(t.whole, p)
			t.words[p] = arg
			continue
		}
		t.narrowed = true
		if reason, err := skipReason(dir, l, file); err != nil {
			return nil, err
		} else if reason != "" {
			// The reason stands behind the file's name.
			why, ok := strings.CutPrefix(reason, "it ")
			if !ok {
				why = "is left out: " + reason
			}
			t.unlinted = append(t.unlinted, report.Unlinted{Filename: file, Reason: why})
			continue
		}
		d := filepath.Dir(file)
		t.files = append(t.files, namedFile{arg: arg, path: file, dir: d, info: info})
		if p := dirPattern(dir, d); !slices.Contains(dirs, p) {
			dirs = append(dirs, p)
			if t.words[p] == "" {
				t.words[p] = arg
			}
		}
	}
	t.patterns = append(slices.Clone(t.whole), dirs...)
	return t, nil
}

// packagePattern returns the pattern that go takes for a target that is no
// file. A target is a path, with or without "./", and an import path only when
// there is no such path. go takes a word without "./" for an import path
// always, so that internal/... would be the packages of the standard library.
func packagePattern(dir, arg string) string {
	arg = filepath.ToSlash(arg)
	if isDirPattern(arg) || importable(arg) != nil || !isPath(dir, arg) {
		return arg
	}
	return "./" + arg
}

// importable returns why a word cannot be a part of an import path, or nil. With
// "./" in front, go would list such a package without its files, and golyze would
// find nothing in it.
func importable(word string) error {
	err := module.CheckImportPath(path.Clean(strings.ReplaceAll(word, "...", "x")))
	if invalid, ok := errors.AsType[*module.InvalidPathError](err); ok {
		return fmt.Errorf("malformed import path %q: %w", word, invalid.Err)
	}
	return err
}

// isPath reports whether a directory matches a word without "./". One that
// starts with "..." names none, and go looks for it in all import paths.
func isPath(dir, word string) bool {
	before, after, wild := strings.Cut(word, "...")
	parent, prefix := path.Split(before)
	switch {
	case !wild:
		return isDir(pathname.In(dir, word))
	case before == "":
		return false
	case prefix == "":
		return isDir(pathname.In(dir, parent))
	}
	entries, err := os.ReadDir(pathname.In(dir, parent))
	if errors.Is(err, fs.ErrPermission) {
		return true
	}
	var level []string
	for _, e := range entries {
		if name := parent + e.Name(); strings.HasPrefix(e.Name(), prefix) && importable(name) == nil && walked(pathname.In(dir, name), e) {
			level = append(level, name)
		}
	}
	if after == "" || after == "/..." {
		return len(level) > 0
	}
	// Such as exam.../lib, where any directory examples is not enough. By level,
	// since a match is most often near the top of a large tree.
	matches := patternRegexp(word)
	for len(level) > 0 {
		if slices.ContainsFunc(level, matches.MatchString) {
			return true
		}
		var next []string
		for _, name := range level {
			entries, _ := os.ReadDir(pathname.In(dir, name))
			for _, e := range entries {
				if below := name + "/" + e.Name(); walked(pathname.In(dir, below), e) {
					next = append(next, below)
				}
			}
		}
		level = next
	}
	return false
}

// walked reports whether go looks into a directory that it comes across for a
// wildcard, and not at a link, another module or testdata.
func walked(name string, d fs.DirEntry) bool {
	return d.IsDir() && !load.SkippedDir(d.Name()) && !load.IsModuleRoot(name)
}

// isDir takes a path that may not be read for a directory: go then says so.
func isDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir() || errors.Is(err, fs.ErrPermission)
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// unlintedDirs returns the directories that the patterns reach into and a run of o
// does not lint. mains are the modules that it lints.
func (t *targets) unlintedDirs(b *buildOf, o Options, mains []string) report.NotLinted {
	args := t.whole
	if o.Workspace {
		args = []string{workspaceTarget}
	}
	// The function takes no patterns for "./...", not for named files alone.
	if len(o.Patterns) > 0 && len(args) == 0 {
		return report.NotLinted{}
	}
	return unlintedDirs(b.dir, b.env(), args, mains, b.lints)
}

// none reports that only skipped files were named. Loading no pattern would
// lint ./... instead.
func (t *targets) none() bool { return t.narrowed && len(t.patterns) == 0 }

// nothing says why each named file is not linted, for a run that lints no
// package: what is not skipped, the build leaves out.
func (t *targets) nothing() []report.Unlinted {
	out := slices.Clone(t.unlinted)
	for _, f := range t.files {
		out = append(out, report.Unlinted{Filename: f.path, Reason: "is excluded by its build constraints"})
	}
	return out
}

// checked counts the directories of the packages that a run lints.
func checked(roots []*load.Package) int {
	dirs := map[string]bool{}
	for _, p := range roots {
		if !p.IsTestMain() {
			dirs[cmp.Or(p.Dir, p.ID)] = true
		}
	}
	return len(dirs)
}

// unanalyzed returns those of the untyped files that the targets cover and no
// configuration ignores.
func (t *targets) unanalyzed(l *config.Lookup, untyped []string) []string {
	if len(untyped) == 0 {
		return nil
	}
	partial := map[string]bool{}
	for p := range t.partial {
		partial[p.Dir] = true
	}
	var out []string
	for _, name := range untyped {
		dir := filepath.Dir(name)
		if partial[dir] && !t.isNamed(name) {
			continue
		}
		if c, err := l.In(dir); err == nil && c.Ignored(name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// skipReason says why a run does not lint a file that was named, or "".
func skipReason(dir string, l *config.Lookup, file string) (string, error) {
	// go never builds names starting with "." or "_". A Go rule is golyze's
	// own module, which `./...` never reaches.
	name := filepath.Base(file)
	switch {
	case !strings.HasSuffix(name, ".go") && !report.IsAssembly(name):
		return "it is not a Go file", nil
	case strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_"):
		return `go skips files whose name starts with "." or "_"`, nil
	}
	c, err := l.In(filepath.Dir(file))
	switch {
	case err != nil:
		return "", &ConfigError{err}
	case c.Ignored(file):
		g, _ := c.IgnoredBy(file)
		return "ignores " + globPlace(dir, g), nil
	case GeneratedFile(file):
		return "it is a generated file", nil
	case ruleFile(file):
		return "it is part of a rule under .golyze/rules", nil
	case report.IsAssembly(name) && noGoFiles(filepath.Dir(file)):
		// go lists no package there, which would be a usage error.
		return "it is in a directory without Go files", nil
	}
	return "", nil
}

// noGoFiles reports whether dir has no file that go takes for a Go file.
func noGoFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		name := e.Name()
		return !e.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_")
	})
}

// GeneratedFile reports whether a Go file has the header of generated code.
func GeneratedFile(file string) bool {
	if fi, err := os.Stat(file); err != nil || load.Endless(fi) {
		return false
	}
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments|parser.PackageClauseOnly)
	return err == nil && ast.IsGenerated(f)
}

// ruleFile goes by the path alone: the rules can be those of a .golyze.yaml
// that applies to no other file of the run.
func ruleFile(file string) bool {
	return strings.Contains(filepath.ToSlash(filepath.Clean(file)), "/.golyze/rules/")
}

// dirPattern is the pattern that names the package in d, from dir.
func dirPattern(dir, d string) string {
	rel, below := pathname.Below(dir, d)
	if !below {
		// The two may reach the module through different symlinks.
		rel, below = pathname.Below(pathname.Real(dir), pathname.Real(d))
	}
	if !below {
		var err error
		if rel, err = filepath.Rel(dir, d); err != nil {
			return d
		}
	}
	if rel = filepath.ToSlash(rel); rel == "." || !below {
		return rel
	}
	return "./" + rel
}

// unmatched returns a usage error when a pattern matched no package, or one of the
// standard library, or one of named is a directory or package of which the build
// has no Go file.
func (t *targets) unmatched(o load.Options, g *load.Graph, l *config.Lookup, named []string) error {
	patterns := t.patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	msgs, unmatched := t.standard(o, g)
	for _, p := range g.Unmatched {
		if i := slices.IndexFunc(patterns, func(pat string) bool { return listedAs(pat) == p }); i >= 0 {
			p = patterns[i]
		}
		msgs = append(msgs, t.noPackages(o, g, p, ""))
		unmatched = append(unmatched, p)
	}
	for _, p := range t.whole {
		written := func(arg string) bool { return packagePattern(o.Dir, arg) == p }
		i := slices.IndexFunc(named, written)
		if i < 0 || severalPackages(p) || !unbuiltTarget(o.Dir, g, l, p) {
			continue
		}
		msgs = append(msgs, named[i]+" matches no packages: build constraints exclude all of its Go files")
		unmatched = append(unmatched, p)
	}
	var refused []string
	// go lists a target it cannot find as a package with an error and no
	// files, under the pattern itself.
	for _, p := range g.Packages {
		if !p.Target || len(p.Errors) == 0 || len(p.Sources)+len(p.Ignored)+len(p.OtherFiles) > 0 {
			continue
		}
		asPattern := false
		for _, pat := range patterns {
			if path.Clean(p.ID) != path.Clean(listedAs(pat)) {
				continue
			}
			asPattern = true
			// go adds such a package also for a wildcard that matched
			// others, when it could not read or name a directory.
			if severalPackages(pat) {
				o.Patterns = []string{pat}
				dirs, err := load.Dirs(o)
				if err != nil {
					return err
				}
				if len(dirs) > 0 {
					// go names directories after walking all of them, and
					// reports an error of the walk first. That one ends the
					// walk, so the listing lacks what comes after.
					if msg := strings.Join(p.Errors, "; "); !strings.HasPrefix(msg, "pattern "+p.ID+": directory ") {
						return errors.New("go list: " + msg)
					}
					continue
				}
			}
			msgs = append(msgs, t.noPackages(o, g, pat, strings.Join(p.Errors, "; ")))
			unmatched = append(unmatched, pat)
		}
		// go has no directory for a package of the module whose import path it does not
		// allow. The run names those that are malformed (see unimportable).
		if asPattern || p.Dir != "" || module.CheckImportPath(p.ID) != nil {
			continue
		}
		if inMain := func(m load.LocalModule) bool { return m.Main && strings.HasPrefix(p.ID+"/", m.Path+"/") }; slices.ContainsFunc(load.ReadModuleInputs(o, g.GoEnv).Modules, inMain) {
			refused = append(refused, p.ID+": "+strings.Join(p.Errors, "; "))
		}
	}
	if len(refused) > 0 {
		return errors.New("go list: " + strings.Join(refused, "\n"))
	}
	if len(msgs) == 0 {
		return nil
	}
	return &UsageError{Err: errors.New(strings.Join(msgs, "\n")), Patterns: unmatched}
}

// listedAs returns the name that go has in its listing for a pattern that it cannot find.
// It takes a word with an @ for a path and a version and cleans the path alone, so that
// a/@b is a@b, and has U+FFFD for each byte that is not UTF-8.
func listedAs(pattern string) string {
	pattern = string([]rune(pattern))
	if i := strings.IndexByte(pattern, '@'); i >= 0 && !isDirPattern(pattern) {
		return path.Clean(pattern[:i]) + pattern[i:]
	}
	return pattern
}

// unbuiltTarget reports whether the build leaves out every Go file of the
// package that pattern names, a directory or an import path. The files on disk
// count, not those listed: with tests off, go does not list the test files that
// the build has. Files that ignores matches are not missed.
func unbuiltTarget(dir string, g *load.Graph, l *config.Lookup, pattern string) bool {
	var pkgDir string
	excluded := map[string]bool{}
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" || p.ID != pattern && (!isDirPattern(pattern) || !pathname.Same(p.Dir, pathname.In(dir, pattern))) {
			continue
		}
		pkgDir = p.Dir
		for _, name := range p.Ignored {
			excluded[filepath.Base(name)] = true
		}
	}
	if len(excluded) == 0 {
		return false
	}
	c, err := l.In(pkgDir)
	if err != nil {
		return false // the run reports it
	}
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return false
	}
	missed := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		if !excluded[name] {
			return false
		}
		missed = missed || !c.Ignored(filepath.Join(pkgDir, name))
	}
	return missed
}

// unreadTargets returns the error that names the files of the targets that go
// cannot read, since their findings would be missing. skipped tells that there
// are some that do not fail this run.
func unreadTargets(o Options, g *load.Graph, tags []string) (skipped bool, err error) {
	within := o.within(tags)
	var msgs []string
	seen := map[string]bool{} // a package with tests is listed more than once
	for _, p := range g.Packages {
		if !p.Target || p.Dir == "" || len(p.Errors) == 0 || seen[p.Dir] {
			continue
		}
		seen[p.Dir] = true
		files := load.Unread(g, tags, p.Dir)
		if len(files) == 0 {
			continue
		}
		skip := o.SkipUnread
		if !skip && within != nil {
			ok, err := within.CoversPackage(p.Dir)
			if err != nil {
				return false, err
			}
			skip = !ok
		}
		for _, f := range files {
			switch {
			case skip && !f.Denied():
				skipped = true
			case f.Path == p.Dir:
				msgs = append(msgs, strings.Join(p.Errors, "; "))
			default:
				msgs = append(msgs, unreadReason(o.Dir, f))
			}
		}
	}
	if len(msgs) > 0 {
		return false, errors.New("go list: " + strings.Join(msgs, "\n"))
	}
	return skipped, nil
}

// unreadReason is go's reason with the path of the file from dir, where go
// gives the name alone.
func unreadReason(dir string, f load.UnreadFile) string {
	msg := f.Err.Error()
	rest, ok := strings.CutPrefix(msg, filepath.Base(f.Path)+": ")
	if !ok {
		return msg
	}
	name := f.Path
	if rel, ok := pathname.Below(dir, name); ok {
		name = rel
	}
	return name + ": " + rest
}

// packageSets are go's names for sets of packages.
var packageSets = []string{"all", "std", "cmd", "work", "tool"}

// severalPackages reports whether pattern is a wildcard or one of packageSets.
func severalPackages(pattern string) bool {
	return strings.Contains(pattern, "...") || slices.Contains(packageSets, pattern)
}

// narrow drops the packages that hold neither a named file nor a package a
// pattern matched.
func (t *targets) narrow(o load.Options, g *load.Graph) error {
	if !t.narrowed {
		return nil
	}
	var wholeDirs []string
	if len(t.whole) > 0 {
		o.Patterns = t.whole
		var err error
		if wholeDirs, err = load.Dirs(o); err != nil {
			return err
		}
	}
	// A file that no root holds and go did not exclude, such as one with
	// another package clause, must not look clean.
	var unbuilt []string
	for _, f := range t.files {
		holds := func(files []string) bool {
			return slices.ContainsFunc(files, func(name string) bool { return pathname.Is(name, f.info) })
		}
		if slices.ContainsFunc(g.Roots, func(p *load.Package) bool { return holds(analyzedFiles(p)) }) ||
			slices.ContainsFunc(g.Packages, func(p *load.Package) bool { return holds(p.Ignored) }) {
			continue
		}
		// go builds no assembly where the constraints leave out every Go file.
		if report.IsAssembly(f.path) && allExcluded(g, f.dir) {
			continue
		}
		var errs []string
		covered := false
		for _, p := range g.Packages {
			if p.Target && pathname.Same(p.Dir, f.dir) {
				errs = append(errs, p.Errors...)
				covered = covered || slices.Contains(g.Roots, p)
			}
		}
		switch {
		// The build leaves it out, and so does the listing.
		case load.Endless(f.info) && len(errs) == 0:
		case covered:
			unbuilt = append(unbuilt, f.dir)
		case len(errs) > 0:
			return fmt.Errorf("%s: go does not build this file: %s", f.arg, strings.Join(errs, "; "))
		}
	}
	// An external test imports the package beside it, whose errors skip the
	// analyzers of the test and so must be reported with it.
	var external []string
	for _, p := range g.Roots {
		if strings.HasSuffix(p.Name, "_test") && slices.ContainsFunc(p.Sources, t.isNamed) {
			external = append(external, p.Dir)
		}
	}
	var roots []*load.Package
	for _, p := range g.Roots {
		inDir := func(d string) bool { return pathname.Same(p.Dir, d) }
		switch {
		// The strings differ only across symlinks, and comparing every
		// root with every directory by stat grows with their product.
		case slices.Contains(wholeDirs, p.Dir) || slices.ContainsFunc(wholeDirs, inDir):
		// Not Built, which would wait for cgo.
		case slices.ContainsFunc(analyzedFiles(p), t.isNamed) || slices.ContainsFunc(unbuilt, inDir) || slices.ContainsFunc(external, inDir):
			t.partial[p] = true
		default:
			continue
		}
		roots = append(roots, p)
	}
	g.Roots = roots
	return nil
}

// allExcluded reports whether the build leaves out every Go file of the
// package in dir, of which go then builds nothing.
func allExcluded(g *load.Graph, dir string) bool {
	excluded := false
	for _, p := range g.Packages {
		if !p.Target || !pathname.Same(p.Dir, dir) {
			continue
		}
		if len(p.Sources) > 0 {
			return false
		}
		excluded = excluded || slices.ContainsFunc(p.Ignored, func(name string) bool { return strings.HasSuffix(name, ".go") })
	}
	return excluded
}

func (t *targets) isNamed(name string) bool {
	named, ok := t.named[name]
	if !ok {
		// A link to a file of another package is a file of its own there.
		named = slices.ContainsFunc(t.files, func(f namedFile) bool { return pathname.Is(name, f.info) && pathname.Same(filepath.Dir(name), f.dir) })
		t.named[name] = named
	}
	return named
}

// report returns what of a root's findings and comments is reported. A fix
// must not change a file whose findings are not reported afterwards.
// Type errors elsewhere in a named file's package stay: they are why the
// file was not fully checked.
func (t *targets) report(p *load.Package, found outcome) outcome {
	if !t.partial[p] {
		return found
	}
	named := found
	named.Issues, named.Suppressed, named.Uses, named.Foreign = nil, nil, nil, nil
	for _, i := range found.Issues {
		if i.Linter == "typecheck" || t.isNamed(i.Pos.Filename) {
			if fix := i.Fix(); fix != nil && slices.ContainsFunc(fix.Edits, func(e report.Edit) bool { return !t.isNamed(e.File) }) {
				i.LeaveOutFix(notNamed)
			}
			named.Issues = append(named.Issues, i)
		}
	}
	for _, i := range found.Suppressed {
		if t.isNamed(i.Pos.Filename) {
			named.Suppressed = append(named.Suppressed, i)
		}
	}
	for _, u := range found.Uses {
		if t.isNamed(u.Pos.Filename) {
			named.Uses = append(named.Uses, u)
		}
	}
	for _, c := range found.Foreign {
		if t.isNamed(c.Pos.Filename) {
			named.Foreign = append(named.Foreign, c)
		}
	}
	return named
}
