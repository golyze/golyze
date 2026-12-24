package engine

import (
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

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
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
	// files are the named Go files to report on.
	files []namedFile
	// skipped are the directories of the named files that are never linted.
	skipped []string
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
		file := absolute(dir, arg)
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
			t.skipped = append(t.skipped, filepath.Dir(file))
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
	if isDirPattern(arg) || !isPath(dir, arg) {
		return arg
	}
	return "./" + arg
}

// isPath reports whether there is a directory that a target without "./" can
// mean. For a wildcard, that is one to look in: a directory called internal for
// internal/..., and one whose name starts with int for int....
func isPath(dir, arg string) bool {
	before, _, wild := strings.Cut(arg, "...")
	parent, prefix := path.Split(before)
	if !wild || prefix == "" {
		return isDir(absolute(dir, before))
	}
	entries, err := os.ReadDir(absolute(dir, parent))
	return errors.Is(err, fs.ErrPermission) || slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return strings.HasPrefix(e.Name(), prefix) && isDir(absolute(dir, parent+e.Name()))
	})
}

// isDir takes a path that may not be read for a directory: go then says so.
func isDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir() || errors.Is(err, fs.ErrPermission)
}

func absolute(dir, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

// none reports that only skipped files were named. Loading no pattern would
// lint ./... instead.
func (t *targets) none() bool { return t.narrowed && len(t.patterns) == 0 }

// skipReason says why a run does not lint a file that was named, or "".
func skipReason(dir string, l *config.Lookup, file string) (string, error) {
	// go never builds names starting with "." or "_". A Go rule is golyze's
	// own module, which `./...` never reaches.
	name := filepath.Base(file)
	switch {
	case !strings.HasSuffix(name, ".go"):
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
	case generatedFile(file):
		return "it is a generated file", nil
	case ruleFile(file):
		return "it is part of a rule under .golyze/rules", nil
	}
	return "", nil
}

func generatedFile(file string) bool {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments|parser.PackageClauseOnly)
	return err == nil && ast.IsGenerated(f)
}

// ruleFile goes by the path alone: the rules can be those of a golyze.yaml
// that applies to no other file of the run.
func ruleFile(file string) bool {
	return strings.Contains(filepath.ToSlash(filepath.Clean(file)), "/.golyze/rules/")
}

// dirPattern is the pattern that names the package in d, from dir.
func dirPattern(dir, d string) string {
	rel, err := filepath.Rel(dir, d)
	if err != nil || outside(rel) {
		// The two may reach the module through different symlinks.
		a, errA := filepath.EvalSymlinks(dir)
		b, errB := filepath.EvalSymlinks(d)
		if errA == nil && errB == nil {
			if r, err2 := filepath.Rel(a, b); err2 == nil && !outside(r) {
				rel, err = r, nil
			}
		}
	}
	if err != nil {
		return d
	}
	rel = filepath.ToSlash(rel)
	if rel == "." || outside(rel) {
		return rel
	}
	return "./" + rel
}

func outside(rel string) bool {
	rel = filepath.ToSlash(rel)
	return rel == ".." || strings.HasPrefix(rel, "../")
}

// unmatched returns a usage error when a pattern matched no package.
func (t *targets) unmatched(o load.Options, g *load.Graph) error {
	patterns := t.patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	var msgs, unmatched []string
	for _, p := range g.Unmatched {
		msgs = append(msgs, t.noPackages(o, g, p, ""))
		unmatched = append(unmatched, p)
	}
	// go lists a target it cannot find as a package with an error and no
	// files, under the pattern itself.
	for _, p := range g.Packages {
		if !p.Target || len(p.Errors) == 0 || len(p.Sources)+len(p.Ignored)+len(p.OtherFiles) > 0 {
			continue
		}
		for _, pat := range patterns {
			if path.Clean(p.ID) != path.Clean(pat) {
				continue
			}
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
	}
	if len(msgs) == 0 {
		return unreadTarget(g, o.Tags)
	}
	return &UsageError{Err: errors.New(strings.Join(msgs, "\n")), Patterns: unmatched}
}

// noPackages says that a pattern matched no package, why, and what to type
// instead. reason is go's error, or "".
func (t *targets) noPackages(o load.Options, g *load.Graph, pattern, reason string) string {
	word := pattern
	if w := t.words[pattern]; w != "" {
		word = w
	}
	// go takes a word that is no path for an import path, and says where in the
	// standard library it is not, or to get a module of that name.
	if strings.Contains(reason, " is not in std") || strings.HasPrefix(reason, "no required module provides package ") {
		reason = ""
	}
	start, hint := absolute(o.Dir, startOf(pattern)), ""
	switch {
	case isDirPattern(pattern) && !isDir(start), reason == "" && !isPath(o.Dir, pattern) && !slices.Contains(packageSets, pattern):
		reason, hint = "there is no such path", inModuleRoot(o.Dir, word)
	case !isDirPattern(pattern):
	case !inMainModule(o, g, start):
		if m := load.ModuleRoot(start); m != "" && m != load.ModuleRoot(o.Dir) {
			hint = "it is in another module: run golyze in " + relative(o.Dir, m)
		}
	case !severalPackages(pattern) && hasGoFiles(start):
		hint = "for the directories below it, use " + strings.TrimSuffix(word, "/") + "/..."
	}
	msg := word + " matches no packages"
	if reason != "" {
		msg += ": " + reason
	}
	if hint != "" {
		msg += " (" + hint + ")"
	}
	return msg
}

// inModuleRoot is the hint for a path that does not exist in dir: the one that
// the root of the module has, or the forms that a target can have.
func inModuleRoot(dir, word string) string {
	word = filepath.ToSlash(word)
	before, _, _ := strings.Cut(word, "...")
	if root := load.ModuleRoot(dir); root != "" && root != dir && before != "" && !filepath.IsAbs(word) && !outside(path.Clean(before)) {
		// Up from dir and down again, since word can hold a wildcard.
		if up, err := filepath.Rel(dir, root); err == nil && exists(filepath.Join(root, before)) {
			return "the root of the module has it: use " + path.Join(filepath.ToSlash(up), word)
		}
	}
	return "a target is a file, a directory such as internal/api, or internal/... for all below it"
}

func exists(name string) bool {
	_, err := os.Stat(name)
	return err == nil
}

// relative is dirPattern for a text.
func relative(dir, to string) string { return strings.TrimPrefix(dirPattern(dir, to), "./") }

func inMainModule(o load.Options, g *load.Graph, dir string) bool {
	root := load.ModuleRoot(dir)
	return slices.ContainsFunc(load.ReadModuleInputs(o, g.GoEnv).Modules, func(m load.LocalModule) bool {
		return m.Main && sameDir(m.Dir, root)
	})
}

// hasGoFiles reports whether dir/... can match a package.
func hasGoFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil // go reports it when it is asked for the directory
		case d.IsDir() && p != dir && (load.SkippedDir(d.Name()) || load.IsModuleRoot(p)):
			return filepath.SkipDir
		case !d.IsDir() && strings.HasSuffix(p, ".go"):
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// unreadTarget returns go's error for a target that may not be read, which has
// none or not all of its files, so that its findings would be missing.
func unreadTarget(g *load.Graph, tags []string) error {
	for _, p := range g.Packages {
		if p.Target && p.Dir != "" && len(p.Errors) > 0 && len(load.Unreadable(g, tags, p.Dir)) > 0 {
			return fmt.Errorf("go list: %s", strings.Join(p.Errors, "; "))
		}
	}
	return nil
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
			return slices.ContainsFunc(files, func(name string) bool { return sameFile(name, f.info) })
		}
		if slices.ContainsFunc(g.Roots, func(p *load.Package) bool { return holds(p.Sources) }) ||
			slices.ContainsFunc(g.Packages, func(p *load.Package) bool { return holds(p.Ignored) }) {
			continue
		}
		var errs []string
		covered := false
		for _, p := range g.Packages {
			if p.Target && sameDir(p.Dir, f.dir) {
				errs = append(errs, p.Errors...)
				covered = covered || slices.Contains(g.Roots, p)
			}
		}
		switch {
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
		inDir := func(d string) bool { return sameDir(p.Dir, d) }
		switch {
		// The strings differ only across symlinks, and comparing every
		// root with every directory by stat grows with their product.
		case slices.Contains(wholeDirs, p.Dir) || slices.ContainsFunc(wholeDirs, inDir):
		// Not GoFiles, which cgo replaces in the background.
		case slices.ContainsFunc(p.Sources, t.isNamed) || slices.ContainsFunc(unbuilt, inDir) || slices.ContainsFunc(external, inDir):
			t.partial[p] = true
		default:
			continue
		}
		roots = append(roots, p)
	}
	g.Roots = roots
	return nil
}

func sameDir(a, b string) bool {
	fi, err := os.Stat(b)
	return err == nil && sameFile(a, fi)
}

func sameFile(name string, info fs.FileInfo) bool {
	fi, err := os.Stat(name)
	return err == nil && os.SameFile(fi, info)
}

func (t *targets) isNamed(name string) bool {
	named, ok := t.named[name]
	if !ok {
		named = slices.ContainsFunc(t.files, func(f namedFile) bool { return sameFile(name, f.info) })
		t.named[name] = named
	}
	return named
}

// report returns what of a root's findings and comments is reported. A fix
// must not change a file whose findings are not reported afterwards.
// Type errors elsewhere in a named file's package stay: they are why the
// file was not fully checked.
func (t *targets) report(p *load.Package, found partPackage) partPackage {
	if !t.partial[p] {
		return found
	}
	named := partPackage{ID: found.ID}
	for _, i := range found.Issues {
		if i.Linter == "typecheck" || t.isNamed(i.Pos.Filename) {
			if fix := i.Fix(); fix != nil && slices.ContainsFunc(fix.Edits, func(e report.Edit) bool { return !t.isNamed(e.File) }) {
				i.SetFix(nil)
			}
			named.Issues = append(named.Issues, i)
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
