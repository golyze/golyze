package engine

import (
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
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
	return slices.ContainsFunc(in.starts, func(s patternStart) bool { return s.dir == dir || s.below && below(s.dir, dir) })
}

// mainModuleOf returns the directory of the innermost main module that has dir
// below it, or "".
func (in *listingInputs) mainModuleOf(dir string) string {
	found := ""
	for _, m := range in.Modules {
		if m.Main && len(m.Dir) > len(found) && below(m.Dir, dir) {
			found = m.Dir
		}
	}
	return found
}

// stampedDirs is what stampDirs found.
type stampedDirs struct {
	stamps []dirStamp
	names  []nameStamp
	seen   map[string]bool // the directories of stamps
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
func (in *listingInputs) stampDirs(configs []*config.Config) stampedDirs {
	w := &dirStamper{stampedDirs: stampedDirs{seen: map[string]bool{}}, in: in, roots: mainModuleDirs(in.g), listed: map[string]bool{}, walked: map[string]bool{}}
	// Rule directories start with a dot, so the walks below skip them.
	for _, c := range configs {
		for _, dir := range c.RuleDirs {
			w.stamp(dir)
		}
	}
	modcache := in.g.GoEnv["GOMODCACHE"]
	var local []*load.Package
	for _, p := range in.g.Packages {
		if p.Dir != "" && !immutable(p, modcache) {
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
	for _, dir := range main {
		w.walk(dir, true)
	}
	// Those that start in testdata or in a directory with "_" or ".".
	for _, s := range in.starts {
		if module := in.mainModuleOf(s.dir); module != "" {
			w.up(s.dir, module)
		}
		if s.below && slices.ContainsFunc(in.Modules, func(m load.LocalModule) bool { return below(m.Dir, s.dir) }) {
			w.walk(s.dir, true)
		}
	}
	// Packages that only an import reaches, there or in a replaced module, and
	// the directories that //go:embed patterns of local packages inspect.
	for _, p := range local {
		root := p.Dir
		if p.Module != nil && p.Module.Dir != "" {
			root = p.Module.Dir
		}
		w.up(p.Dir, root)
		for _, pattern := range p.EmbedPatterns {
			w.embed(p.Dir, pattern)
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
	// embedWalked tracks directories walked for //go:embed: 1 without all:, 2 with all:.
	embedWalked map[string]uint8
}

// stamp records dir, unless it is recorded, and returns what it holds.
func (w *dirStamper) stamp(dir string) []fs.DirEntry {
	fi, err := os.Stat(dir)
	if err != nil {
		return nil
	}
	// One that cannot be read is stamped too: its permissions coming back
	// change what go lists.
	entries, err := os.ReadDir(dir)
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

// up stamps the directory of a package and those above it up to root, that of
// its module: a go.mod in one of them would make the package part of another.
// It does not end at a directory that is recorded already: those above a rule
// directory, or above one where a pattern starts, may not be.
func (w *dirStamper) up(dir, root string) {
	for {
		if !w.seen[dir] {
			w.stamp(dir)
		}
		if dir == root || !below(root, dir) {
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

// embed stamps the directories that a //go:embed pattern inspects in dir, so
// that a go.mod or file added to or removed from an embedded directory — also
// one that walk skips, such as testdata or a directory with "_" or "." —
// invalidates the listing.
func (w *dirStamper) embed(dir, pattern string) {
	glob, all := strings.CutPrefix(pattern, "all:")
	if glob == "." || !fs.ValidPath(glob) {
		return
	}
	if _, err := path.Match(glob, ""); err != nil {
		return
	}
	elems := strings.Split(glob, "/")
	cur := []string{dir}
	for i, elem := range elems {
		last := i == len(elems)-1
		meta := strings.ContainsAny(elem, `*?[\`)
		var next []string
		for _, d := range cur {
			if !meta {
				if !w.seen[d] {
					w.stamp(d)
				}
				child := filepath.Join(d, elem)
				fi, err := os.Lstat(child)
				if err != nil {
					continue
				}
				if !last {
					if fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 && isDir(child) {
						next = append(next, child)
					}
				} else if fi.IsDir() && !isEmbedVCS(elem) {
					w.walkEmbed(child, all)
				}
				continue
			}
			for _, e := range w.stamp(d) {
				if ok, _ := path.Match(elem, e.Name()); !ok {
					continue
				}
				child := filepath.Join(d, e.Name())
				if !last {
					if e.IsDir() || e.Type()&fs.ModeSymlink != 0 && isDir(child) {
						next = append(next, child)
					}
				} else if e.IsDir() && !isEmbedVCS(e.Name()) {
					w.walkEmbed(child, all)
				}
			}
		}
		cur = next
		if len(cur) == 0 {
			return
		}
	}
}

// walkEmbed stamps dir and the subdirectories below it that //go:embed reads.
// A subdirectory with a go.mod is stamped before stopping, so removing its
// go.mod invalidates the listing too.
func (w *dirStamper) walkEmbed(dir string, all bool) {
	need := uint8(1)
	if all {
		need = 2
	}
	if w.embedWalked[dir] >= need {
		return
	}
	if w.embedWalked == nil {
		w.embedWalked = map[string]uint8{}
	}
	w.embedWalked[dir] = need
	entries := w.stamp(dir)
	if hasEmbedGoMod(dir, entries) {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if isEmbedVCS(name) || !all && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
			continue
		}
		w.walkEmbed(filepath.Join(dir, name), all)
	}
}

func hasEmbedGoMod(dir string, entries []fs.DirEntry) bool {
	for _, e := range entries {
		if e.Name() == "go.mod" {
			if e.Type()&fs.ModeSymlink == 0 {
				return true
			}
			_, err := os.Stat(filepath.Join(dir, "go.mod")) //golyze:ignore local/moduleroot -- go leaves out a directory with any go.mod when it embeds files
			return err == nil
		}
	}
	return false
}

func isEmbedVCS(name string) bool {
	return name == ".git" || name == ".hg" || name == ".svn" || name == ".bzr"
}
