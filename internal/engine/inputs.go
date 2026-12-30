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

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
)

// listingInputs is what decides which packages and files go lists for a run,
// beside the environment (see relevantEnv) and the listed files themselves.
// Every check of whether a listing still holds compares what this records, so
// an input that is added here reaches all of them.
type listingInputs struct {
	load.ModuleInputs
	g    *load.Graph
	tags []string
	// starts is where the patterns match directories. A path that a pattern
	// does not match can be in it, but not the other way around.
	starts []patternStart
	// workspace is the directory of the go.work when all of its modules are a target. A
	// run names the modules below it that it does not lint.
	workspace string
}

type patternStart struct {
	dir   string
	below bool // also the directories below dir
}

func newListingInputs(g *load.Graph, o load.Options) *listingInputs {
	in := &listingInputs{ModuleInputs: load.ReadModuleInputs(o, g.GoEnv), g: g, tags: o.Tags}
	patterns := o.Patterns
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	for _, p := range patterns {
		in.starts = append(in.starts, in.startsOf(p)...)
	}
	if slices.Contains(patterns, workspaceTarget) {
		in.workspace = workspaceRoot(g.GoEnv)
	}
	return in
}

func (in *listingInputs) startsOf(pattern string) []patternStart {
	several := severalPackages(pattern)
	if isDirPattern(pattern) {
		dir := startOf(pattern)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(in.Dir, dir)
		}
		return []patternStart{{filepath.Clean(dir), several}}
	}
	var out []patternStart
	before, _, wild := strings.Cut(pattern, "...")
	for _, m := range in.Modules {
		rel, inside := strings.CutPrefix(before, m.Path)
		switch {
		case wild && strings.HasPrefix(m.Path, before), several && !wild && m.Main:
			out = append(out, patternStart{m.Dir, true})
		case inside && (rel == "" || strings.HasPrefix(rel, "/")):
			if wild {
				rel = path.Dir(rel + "x")
			}
			out = append(out, patternStart{filepath.Join(m.Dir, filepath.FromSlash(rel)), wild})
		}
	}
	return out
}

func (in *listingInputs) matched(dir string) bool {
	return slices.ContainsFunc(in.starts, func(s patternStart) bool { return s.dir == dir || s.below && pathname.Within(s.dir, dir) })
}

// mainModuleOf returns the directory of the innermost main module that has dir
// below it, or "".
func (in *listingInputs) mainModuleOf(dir string) string {
	found := ""
	for _, m := range in.Modules {
		if m.Main && len(m.Dir) > len(found) && pathname.Within(m.Dir, dir) {
			found = m.Dir
		}
	}
	return found
}

// stampedDirs is what stampDirs found.
type stampedDirs struct {
	stamps []dirStamp
	names  []nameStamp
	seen   map[string]bool // the directories of stamps, and those that cacheDir is for
	// cacheDir is manifest.CacheDir.
	cacheDir nameStamp
	// configs are the .golyze.yaml files in the directories.
	configs []string
	// modules are the go.mod files of nested modules, whose ignore directives
	// decide which modules in them a run names as not linted.
	modules []string
	// leftOut are the Go files of directories that the patterns match, but
	// which go lists no package in: a build constraint leaves each of them out.
	leftOut []string
	// invalid are the Go files that go cannot open or parse, and the test files that
	// the run does not read. A change can make them sources, or go refuse the package.
	invalid []string
	// absent are the paths that hold nothing and would be packages of the run.
	absent []string
}

// stampDirs records the rule directories and those that go reads to list the
// packages, whose modification times change when files are added or removed.
// cacheDir has the names from before the listing.
func (in *listingInputs) stampDirs(configs []*config.Config, cacheDir nameStamp) stampedDirs {
	w := &dirStamper{stampedDirs: stampedDirs{seen: map[string]bool{}}, in: in, roots: mainModuleDirs(in.g), listed: map[string]bool{}, walked: map[string]bool{}}
	// Rule directories start with a dot, so the walks below skip them.
	for _, c := range configs {
		for _, dir := range c.RuleDirs {
			w.stamp(dir)
		}
	}
	modcache := in.g.ModCache()
	var local []*load.Package
	for _, p := range in.g.Packages {
		if p.Dir != "" && !modcache.Immutable(p) {
			w.listed[p.Dir] = true
			local = append(local, p)
			invalid := slices.Concat(p.Invalid, p.UnreadTests())
			if len(p.Errors) > 0 {
				for _, u := range load.Unread(in.g, in.tags, p.Dir) {
					if !u.Denied() {
						invalid = append(slices.Clip(invalid), u.Path)
					}
				}
			}
			for _, name := range invalid {
				// Reading a device might not end. A link that leads nowhere counts
				// too: its directory does not show that the target appears.
				if fi, err := os.Stat(name); err != nil || fi.Mode().IsRegular() {
					w.invalid = append(w.invalid, name)
				}
			}
		}
	}
	main := slices.Collect(maps.Keys(w.roots))
	for _, s := range in.starts {
		w.roots[s.dir] = w.roots[s.dir] || s.below
	}
	// In a module's own directory, a new package can have the name of an entry, as
	// pkg/db has.
	if !w.roots[cacheDir.Path] {
		w.cache = cacheDir
	}
	for _, dir := range main {
		w.walk(dir, true)
	}
	switch {
	case in.workspace == "":
	case load.ModuleRoot(in.workspace) != "":
		w.walk(in.workspace, false)
	default:
		w.walkAbove(in.workspace)
	}
	// Those that start in testdata or in a directory with "_" or ".".
	for _, s := range in.starts {
		if module := in.mainModuleOf(s.dir); module != "" {
			w.up(s.dir, module)
		}
		if s.below && slices.ContainsFunc(in.Modules, func(m load.LocalModule) bool { return pathname.Within(m.Dir, s.dir) }) {
			w.walk(s.dir, true)
		}
	}
	// Packages that only an import reaches, there or in a replaced module.
	for _, p := range local {
		root := p.Dir
		if p.Module != nil && p.Module.Dir != "" {
			root = p.Module.Dir
		}
		w.up(p.Dir, root)
		// The walks above leave out testdata and names with "_" or ".", which a
		// pattern of go:embed can name.
		for _, dir := range load.EmbedDirs(p.Dir, p.EmbedPatterns) {
			if !w.seen[dir] {
				w.stamp(dir)
			}
		}
	}
	// An import that go found nowhere, or in another module than one whose path
	// it starts with, changes when a package is added in that one.
	for _, p := range in.g.Packages {
		if p.Standard || p.ForTest != "" || p.IsTestMain() {
			continue
		}
		for _, m := range in.Modules {
			if rel, ok := strings.CutPrefix(p.PkgPath, m.Path); ok && (rel == "" || strings.HasPrefix(rel, "/")) {
				if dir := filepath.Join(m.Dir, filepath.FromSlash(rel)); dir != p.Dir {
					w.missing(dir, m.Dir)
				}
			}
		}
	}
	return w.stampedDirs
}

type dirStamper struct {
	stampedDirs
	in *listingInputs
	// roots are the directories of the main modules, and where patterns start.
	roots  map[string]bool
	listed map[string]bool // directories of packages that can change
	// walked are the directories whose subdirectories are stamped, too. One
	// that is only in seen still has to be walked when a pattern reaches it.
	walked map[string]bool
	cache  nameStamp // becomes cacheDir once a walk reaches it
}

// stamp records dir, unless it is recorded, and returns what it holds, without what
// golyze stored there.
func (w *dirStamper) stamp(dir string) []fs.DirEntry {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil
	}
	// One that cannot be read is stamped too: its permissions coming back
	// change what go lists.
	entries, err := os.ReadDir(dir)
	if others, ok := cache.Others(w.cache.Path, dir, entries); ok {
		w.seen[dir], w.cacheDir = true, w.cache
		return others
	}
	if !w.seen[dir] {
		w.seen[dir] = true
		w.stamps = append(w.stamps, newDirStamp(dir, fi))
		if err == nil {
			w.names = append(w.names, nameStamp{dir, dirNamesKey(entries)})
		}
	}
	return entries
}

// walk stamps dir and the directories below it, also those of nested modules
// and vendor. matches is false for these, which no pattern matches.
func (w *dirStamper) walk(dir string, matches bool) {
	if w.walked[dir] {
		return
	}
	w.walked[dir] = true
	var goFiles []string
	entries := w.stamp(dir)
	if w.roots[dir] {
		matches = true
	} else if slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == "go.mod" && !e.IsDir() }) {
		matches = false
		w.modules = append(w.modules, filepath.Join(dir, "go.mod"))
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case name == config.FileName:
			w.configs = append(w.configs, filepath.Join(dir, name))
		case e.IsDir():
			if name == "vendor" || !load.SkippedDir(name) {
				w.walk(filepath.Join(dir, name), matches && name != "vendor")
			}
		case strings.HasSuffix(name, ".go") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && !load.EndlessGoFile(dir, e):
			goFiles = append(goFiles, filepath.Join(dir, name))
		}
	}
	if len(goFiles) == 0 || !matches || w.listed[dir] || !w.in.matched(dir) {
		return
	}
	if module := w.in.mainModuleOf(dir); module == "" || !load.IgnoredByGoMod(module, dir) {
		w.leftOut = append(w.leftOut, goFiles...)
	}
}

// walkAbove stamps dir, which is in no module, and what walker goes through below it to
// find the modules that the go.work leaves out.
func (w *dirStamper) walkAbove(dir string) {
	for _, e := range w.stamp(dir) {
		if !e.IsDir() || load.SkippedDir(e.Name()) {
			continue
		}
		switch at := filepath.Join(dir, e.Name()); {
		case e.Name() == "node_modules":
		case apart(at, w.mains()):
			w.stamp(at) // which shows that its .git goes away
		case load.IsModuleRoot(at):
			w.walk(at, false)
		default:
			w.walkAbove(at)
		}
	}
}

// mains are the directories of the main modules, also of those without a package.
func (w *dirStamper) mains() iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, m := range w.in.Modules {
			if m.Main && !yield(m.Dir) {
				return
			}
		}
	}
}

// up stamps the directory of a package and those above it up to root, that of
// its module: a go.mod in one of them would make the package part of another.
// It does not end at a directory that is recorded already: those above a rule
// directory, or above one where a pattern starts, may not be.
func (w *dirStamper) up(dir, root string) {
	for {
		if !w.seen[dir] {
			w.stamp(dir)
		}
		if dir == root || !pathname.Within(root, dir) {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// missing records a directory of the module in root that holds no package of
// the run, so that one added there is seen.
func (w *dirStamper) missing(dir, root string) {
	if _, err := os.Stat(dir); err == nil {
		w.up(dir, root)
	} else if !w.shows(dir) && !slices.Contains(w.absent, dir) {
		w.absent = append(w.absent, dir)
	}
}

// shows reports whether the stamp of a directory changes when a path appears
// that holds nothing now: that of the nearest directory above it.
func (d stampedDirs) shows(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if d.seen[dir] {
			return true
		}
		if _, err := os.Lstat(dir); err == nil || filepath.Dir(dir) == dir {
			return false
		}
	}
}
