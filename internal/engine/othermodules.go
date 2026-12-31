package engine

import (
	"io/fs"
	"iter"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// unlintedDirs returns the directories of the modules that a run of args in dir
// does not lint, though a `...` target among them would cover their directory
// without its go.mod, and the directories that such a target covers and go cannot
// import a package from. The target `work` covers the directory of the go.work, or the
// module without one. mains are the directories of the modules that go lints, and env is
// what go env says. It leaves out those of which lints says that they have no file to
// lint.
func unlintedDirs(dir string, env map[string]string, args, mains []string, lints func(dir string) bool) report.NotLinted {
	if len(args) == 0 {
		args = []string{"./..."}
	}
	w := walker{main: map[string]bool{}, left: caches(env["GOMODCACHE"])}
	for _, m := range mains {
		w.main[pathname.Real(m)] = true
	}
	var work []string
	if slices.Contains(args, workspaceTarget) {
		// Also those without a package, which go passes over.
		for _, m := range load.ReadModuleInputs(load.Options{Dir: dir}, env).Modules {
			if m.Main {
				work = append(work, pathname.Real(m.Dir))
				w.main[pathname.Real(m.Dir)] = true
			}
		}
	}
	here := pathname.Real(dir)
	// spelled returns p under the spelling of dir, which the configurations and
	// the other paths of a run follow.
	spelled := func(p string) string {
		if rel, err := filepath.Rel(here, p); err == nil {
			return filepath.Join(dir, rel)
		}
		return p
	}
	modules, unimportable := map[string]bool{}, map[string]bool{}
	for _, pattern := range args {
		if pattern == workspaceTarget {
			w.module = func(dir string) { modules[dir] = true }
			w.unimportable = func(dir string) {
				if lints(spelled(dir)) {
					unimportable[dir] = true
				}
			}
			w.workspace(workspaceRoot(env), work)
			continue
		}
		if !strings.Contains(pattern, "...") {
			continue
		}
		// The own lister reads a bare "..." as "./...".
		if pattern == "..." {
			pattern = "./..."
		}
		// add takes the directories below start whose names the pattern matches,
		// where name says what go would call one.
		add := func(start, root, pattern string, name func(dir string) string) {
			matches := patternRegexp(pattern).MatchString
			w.module = func(dir string) {
				if matches(name(dir)) {
					modules[dir] = true
				}
			}
			w.unimportable = func(dir string) {
				if matches(name(dir)) && lints(spelled(dir)) {
					unimportable[dir] = true
				}
			}
			w.walk(start, root, true)
		}
		if isDirPattern(pattern) {
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(dir, pattern)
			}
			from := startOf(pattern)
			start := pathname.Real(from)
			add(start, load.ModuleRoot(start), filepath.ToSlash(start+pattern[len(from):]), filepath.ToSlash)
			continue
		}
		// Of import paths, a module holds those below its own.
		for _, m := range mains {
			data, err := os.ReadFile(filepath.Join(m, "go.mod"))
			if err != nil || modfile.ModulePath(data) == "" {
				continue
			}
			start := pathname.Real(m)
			add(start, start, pattern, func(dir string) string {
				rel, _ := filepath.Rel(start, dir)
				return path.Join(modfile.ModulePath(data), filepath.ToSlash(rel))
			})
		}
	}
	sorted := func(found map[string]bool) []string {
		var out []string
		for p := range found {
			out = append(out, spelled(p))
		}
		slices.Sort(out)
		return out
	}
	return report.NotLinted{OtherModules: sorted(modules), Unimportable: sorted(unimportable)}
}

// OtherModules returns the directories of the modules below the one in dir, also
// those within another one.
func OtherModules(dir string) []string {
	env := load.ReadGoEnv(load.Options{Dir: dir})
	return unlintedDirs(dir, env, nil, []string{dir}, func(string) bool { return false }).OtherModules
}

// NearestModules returns up to most modules with a package below dir, which is in no
// module, the nearest ones first. It gives up after a number of directories, since dir
// can be one such as a home directory, and leaves out what a pattern of a module does.
func NearestModules(dir string, most int) []string {
	const limit = 2000
	env := load.ReadGoEnv(load.Options{Dir: dir})
	here, left := pathname.Real(dir), caches(env["GOMODCACHE"])
	type level struct {
		dir, module string
		ignored     func(dir string) bool // by the go.mod of the module
		inPackages  func(file string) bool
	}
	var found []string
	next := []level{{dir: here}}
	for read := 0; len(next) > 0 && read < limit && len(found) < most; read++ {
		at := next[0]
		next = next[1:]
		if load.IsModuleRoot(at.dir) {
			at.module, at.ignored, at.inPackages = at.dir, load.Ignores(at.dir), load.InPackages(at.dir, env)
		}
		entries, _ := os.ReadDir(at.dir) // a run in the module says why it cannot be read
		for _, e := range entries {
			name, p := e.Name(), filepath.Join(at.dir, e.Name())
			switch {
			case load.SkippedDir(name) || name == "node_modules" || left[p]:
			case e.IsDir():
				if at.module == "" || !at.ignored(p) {
					next = append(next, level{p, at.module, at.ignored, at.inPackages})
				}
			case at.module != "" && filepath.Ext(name) == ".go" && !slices.Contains(found, at.module) && at.inPackages(p):
				found = append(found, at.module)
			}
		}
	}
	for i, m := range found {
		if rel, err := filepath.Rel(here, m); err == nil {
			found[i] = filepath.Join(dir, rel) // as dir is spelled
		}
	}
	return found
}

// ModulesOutsidePatterns returns those of the modules below the one in dir that
// OtherModules leaves out only because a name on the way starts with "_" or ".".
func ModulesOutsidePatterns(dir string, modules []string) []string {
	if len(modules) == 0 {
		return nil
	}
	left := caches(load.ReadGoEnv(load.Options{Dir: dir})["GOMODCACHE"])
	return slices.DeleteFunc(slices.Clone(modules), func(m string) bool {
		rel, ok := pathname.Below(dir, m)
		if !ok || rel == "." {
			return true
		}
		outside, at, ignored := false, dir, load.Ignores(dir)
		for name := range strings.SplitSeq(rel, string(filepath.Separator)) {
			at = filepath.Join(at, name)
			switch {
			// The module of golyze's Go rules is in .golyze.
			case name == "vendor" || name == "testdata" || name == ".golyze" || ignored(at) || left[at]:
				return true
			case load.SkippedDir(name):
				outside = true
			}
			if load.IsModuleRoot(at) {
				ignored = load.Ignores(at)
			}
		}
		return !outside || !load.IsModuleRoot(m)
	})
}

// caches are the directories of golyze's cache and of go's modules. One in a
// module has modules of its own, those of golyze's Go rules or of go.
func caches(modcache string) map[string]bool {
	out := map[string]bool{}
	for _, s := range []string{cache.DefaultDir(), modcache} {
		if s != "" {
			out[pathname.Real(s)] = true
		}
	}
	return out
}

// ConfigsBelow lists the configuration files in dir and below, where a run that
// starts in dir finds those of Go files. It goes into other modules too: go
// lints those of a workspace when a target names them.
func ConfigsBelow(dir string) []string {
	// By go env, which knows the default below GOPATH and what go env -w set.
	here, left := pathname.Real(dir), caches(load.ReadGoEnv(load.Options{Dir: dir})["GOMODCACHE"])
	var out []string
	var walk func(start, root string)
	walk = func(start, root string) {
		ignored := load.Ignores(root)
		// A run reports what cannot be read.
		_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
			case !d.IsDir():
				if rel, err := filepath.Rel(here, p); err == nil && d.Name() == config.FileName {
					// Under the spelling of dir, as config.Lookup names it.
					out = append(out, filepath.Join(dir, rel))
				}
			case p == start:
			case load.SkippedDir(d.Name()) || ignored(p) || left[p]:
				return filepath.SkipDir
			case load.IsModuleRoot(p):
				// It has ignore directives of its own.
				walk(p, p)
				return filepath.SkipDir
			}
			return nil
		})
	}
	walk(here, load.ModuleRoot(here))
	slices.Sort(out)
	return out
}

// ExcludedIn returns the files of a module of the run that its build leaves out and that
// it would lint in another one, also in directories without any other Go file. The run
// needs to have Excluded.
func (r *Result) ExcludedIn(module string, t *Targets) ([]string, error) {
	alone, err := excludedAlone(module, load.ReadGoEnv(load.Options{Dir: module})["GOMODCACHE"], load.Options{Tags: r.Tags}, r.Packages)
	if err != nil {
		return nil, err
	}
	inPackage := map[string]bool{}
	for _, d := range r.Packages[module] {
		inPackage[pathname.Real(d)] = true
	}
	return slices.DeleteFunc(append(slices.DeleteFunc(slices.Clone(r.Excluded), func(f string) bool { return !inPackage[pathname.Real(filepath.Dir(f))] }), alone...), func(f string) bool {
		return !t.Lints(module, f, false)
	}), nil
}

// buildsBeside is OfBaseline.Beside for OfBaseline.Fewer.
func (r *Result) buildsBeside(o Options) (map[string]map[string]load.OtherBuild, error) {
	var out map[string]map[string]load.OtherBuild
	for module, entries := range r.OfBaseline.Fewer {
		files, err := r.ExcludedIn(module, &Targets{o: o})
		if err != nil {
			return nil, err
		}
		files = slices.DeleteFunc(files, func(f string) bool { return !strings.HasSuffix(f, ".go") })
		beside := load.BuildsBeside(r.Tags, files)
		for entry := range entries {
			e, err := baseline.ParseEntry(entry)
			if err != nil {
				continue
			}
			if b, ok := beside(filepath.Join(module, filepath.FromSlash(e.Dir), e.FileName())); ok {
				if out == nil {
					out = map[string]map[string]load.OtherBuild{}
				}
				if out[module] == nil {
					out[module] = map[string]load.OtherBuild{}
				}
				out[module][entry] = b
			}
		}
	}
	return out, nil
}

// excludedAlone returns the files that the build leaves out in the directories of the
// module in dir that have no other Go file. go takes them for no packages, so they
// are not among packages, the directories of those by module.
func excludedAlone(dir, modcache string, o load.Options, packages map[string][]string) ([]string, error) {
	has := map[string]bool{}
	for _, dirs := range packages {
		for _, d := range dirs {
			has[pathname.Real(d)] = true
		}
	}
	root := load.ModuleRoot(dir)
	if root == "" {
		return nil, nil
	}
	here, left := pathname.Real(root), caches(modcache)
	ignored := load.Ignores(here)
	found := map[string]bool{}
	var patterns []string
	// A run reports what cannot be read.
	_ = filepath.WalkDir(here, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir():
			if p != here && (load.SkippedDir(d.Name()) || ignored(p) || left[p] || load.IsModuleRoot(p)) {
				return filepath.SkipDir
			}
		case strings.HasSuffix(p, ".go") && !has[filepath.Dir(p)] && !found[filepath.Dir(p)]:
			found[filepath.Dir(p)] = true
			patterns = append(patterns, dirPattern(here, filepath.Dir(p)))
		}
		return nil
	})
	var out []string
	o.Dir = root
	for o.Patterns = range slices.Chunk(patterns, 500) {
		files, err := load.Excluded(o)
		if err != nil {
			return nil, err
		}
		out = append(out, files...)
	}
	return out, nil
}

// walker looks for what go does not lint in the directories of a module.
type walker struct {
	main map[string]bool // the modules that go lints
	left map[string]bool // directories to leave out
	// module is called with each other module, and unimportable with each
	// directory whose name a package that go can import cannot have.
	module, unimportable func(dir string)
	// walked are the modules that a walk went through, when it can meet one twice.
	walked map[string]bool
}

// workspaceTarget is the target for all modules of the go.work.
const workspaceTarget = "work"

// workspaceRoot returns the directory of the go.work in use, or "".
func workspaceRoot(env map[string]string) string {
	if file := env["GOWORK"]; file != "" && file != "off" {
		return filepath.Dir(file)
	}
	return ""
}

// workspace goes through the directories below root, that of the go.work or "", and
// those of the modules that it uses, which can be elsewhere.
func (w walker) workspace(root string, modules []string) {
	w.walked = map[string]bool{}
	if root != "" {
		root = pathname.Real(root)
		module := load.ModuleRoot(root)
		if module == root {
			w.walked[root] = true
			if !w.main[root] {
				w.module(root)
			}
		}
		w.walk(root, module, w.main[root])
	}
	for _, m := range modules {
		if !w.walked[m] {
			w.walked[m] = true
			w.walk(m, m, true)
		}
	}
}

// apart reports whether a directory that is in no module, below that of a go.work, has
// code of others: the packages of npm, or a repository without a module of the
// workspace, as where the go.work is above several clones. No go.mod can leave it out
// with an ignore directive.
func apart(dir string, used iter.Seq[string]) bool {
	if filepath.Base(dir) == "node_modules" {
		return true
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return false
	}
	for m := range used {
		if m == dir || pathname.Within(dir, m) {
			return false
		}
	}
	return true
}

// walk goes through the directories below start, leaving out what a pattern of
// the module in root leaves out, and through the modules in them. linted says
// whether go lints the module in root. In one that it does not lint, only the
// modules count, since the names of directories there decide nothing.
func (w walker) walk(start, root string, linted bool) {
	ignored := load.Ignores(root)
	// What cannot be read, go reports when it lints.
	_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || !d.IsDir():
			return nil
		case p == start:
			return nil
		case load.SkippedDir(d.Name()) || ignored(p) || w.left[p] || w.walked[p]:
			return filepath.SkipDir
		case root == "" && apart(p, maps.Keys(w.main)):
			return filepath.SkipDir
		case !load.IsModuleRoot(p):
			// Below start, which has another path in the module when a link leads there.
			rel, err := filepath.Rel(start, p)
			// The module path stands in front of rel in the import path, so a rel that
			// starts with "-" is fine, which CheckImportPath rejects for a whole path.
			if linted && root != "" && err == nil && module.CheckImportPath("x/"+filepath.ToSlash(rel)) != nil {
				w.unimportable(p)
			}
			return nil
		case !w.main[p]:
			w.module(p)
		}
		if w.walked != nil {
			w.walked[p] = true
		}
		// It has ignore directives of its own.
		w.walk(p, p, w.main[p])
		return filepath.SkipDir
	})
}
