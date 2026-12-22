package load

import (
	"bufio"
	"bytes"
	"go/version"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// moduleSet resolves import paths to module directories the way go does,
// for one main module whose graph is pruned (go 1.17 or later) or
// vendored, and for a workspace. Anything else declines.
type moduleSet struct {
	mains     []*mainModule // in go.work's use order
	workspace bool
	modcache  string
	toolchain string // go env GOVERSION
	vendor    bool
	// selected is the version go uses of each module that is not a main
	// module: for one main module, the version its go.mod requires (go
	// checks the rest of the graph agrees, see spotCheck); for a
	// workspace, the version the module graph selects.
	selected map[string]string
	// workReplace holds go.work's replace directives by "path@version"
	// and "path@" (any version), local paths made absolute.
	workReplace map[string]modfile.Replace
	sums        map[string]bool    // "path version" and "path version/go.mod"
	vendored    map[string]*Module // vendor mode: package path → module

	mu      sync.Mutex
	records map[string]*Module // "path@version" → record
	checked map[string]error   // spot check per module
}

type mainModule struct {
	Module
	ignore  []string                   // go.mod ignore directives
	replace map[string]modfile.Replace // as in moduleSet.workReplace, paths as written
}

func loadModuleSet(env map[string]string, modFlag string) (*moduleSet, error) {
	ms := &moduleSet{
		modcache:    env["GOMODCACHE"],
		toolchain:   env["GOVERSION"],
		selected:    map[string]string{},
		workReplace: map[string]modfile.Replace{},
		sums:        map[string]bool{},
		records:     map[string]*Module{},
		checked:     map[string]error{},
	}
	if w := env["GOWORK"]; w != "" && w != "off" {
		if err := ms.loadWorkspace(w, modFlag); err != nil {
			return nil, err
		}
		return ms, nil
	}
	m, f, err := readMain(env["GOMOD"])
	if err != nil {
		return nil, err
	}
	if version.Compare("go"+m.GoVersion, "go1.17") < 0 {
		return nil, decline("go %s: module graph is not pruned", m.GoVersion)
	}
	if version.Compare("go"+m.GoVersion, ms.toolchain) > 0 {
		return nil, decline("go.mod needs go %s", m.GoVersion)
	}
	ms.mains = []*mainModule{m}
	for _, r := range f.Require {
		if v, ok := ms.selected[r.Mod.Path]; ok && semver.Compare(v, r.Mod.Version) >= 0 {
			continue
		}
		ms.selected[r.Mod.Path] = r.Mod.Version
	}
	for _, x := range f.Exclude {
		if ms.selected[x.Mod.Path] == x.Mod.Version {
			return nil, decline("go.mod excludes a required version of %s", x.Mod.Path)
		}
	}
	switch modFlag {
	case "vendor":
		ms.vendor = true
	case "":
		if fi, err := os.Stat(filepath.Join(m.Dir, "vendor")); err == nil && fi.IsDir() && version.Compare("go"+m.GoVersion, "go1.14") >= 0 {
			ms.vendor = true
		}
	}
	if ms.vendor {
		if err := ms.readVendor(f); err != nil {
			return nil, err
		}
		return ms, nil
	}
	if err := ms.readSums(filepath.Join(m.Dir, "go.sum")); err != nil {
		return nil, err
	}
	return ms, nil
}

// readMain reads the go.mod of a main module.
func readMain(gomod string) (*mainModule, *modfile.File, error) {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return nil, nil, decline("reading go.mod: %v", err)
	}
	f, err := modfile.Parse(gomod, data, nil)
	if err != nil {
		return nil, nil, decline("go.mod: %v", err)
	}
	if f.Module == nil {
		return nil, nil, decline("%s has no module line", gomod)
	}
	if f.Go == nil {
		return nil, nil, decline("%s has no go line", gomod)
	}
	m := &mainModule{Module: Module{Path: f.Module.Mod.Path, Main: true, Dir: filepath.Dir(gomod), GoVersion: f.Go.Version}, replace: map[string]modfile.Replace{}}
	for _, r := range f.Replace {
		k := r.Old.Path + "@" + r.Old.Version
		if old, dup := m.replace[k]; dup && old.New != r.New {
			return nil, nil, decline("%s replaces %s twice", gomod, k)
		}
		m.replace[k] = *r
	}
	for _, ig := range f.Ignore {
		m.ignore = append(m.ignore, ig.Path)
	}
	return m, f, nil
}

func (ms *moduleSet) readSums(file string) error {
	sum, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return decline("reading %s: %v", file, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(sum))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) == 3 {
			ms.sums[fs[0]+" "+fs[1]] = true
		}
	}
	return nil
}

// loadWorkspace reads go.work, its modules and the module graph.
func (ms *moduleSet) loadWorkspace(gowork, modFlag string) error {
	ms.workspace = true
	data, err := os.ReadFile(gowork)
	if err != nil {
		return decline("reading go.work: %v", err)
	}
	wf, err := modfile.ParseWork(gowork, data, nil)
	if err != nil {
		return decline("go.work: %v", err)
	}
	if wf.Go == nil {
		return decline("go.work has no go line")
	}
	if version.Compare("go"+wf.Go.Version, ms.toolchain) > 0 {
		return decline("go.work needs go %s", wf.Go.Version)
	}
	wdir := filepath.Dir(gowork)
	if modFlag == "vendor" {
		return decline("workspace vendor mode")
	}
	if fi, err := os.Stat(filepath.Join(wdir, "vendor")); err == nil && fi.IsDir() {
		return decline("workspace vendor directory")
	}
	for _, r := range wf.Replace {
		k := r.Old.Path + "@" + r.Old.Version
		nr := *r
		if nr.New.Version == "" && !filepath.IsAbs(nr.New.Path) {
			nr.New.Path = filepath.Join(wdir, nr.New.Path)
		}
		if old, dup := ms.workReplace[k]; dup && old.New != nr.New {
			return decline("go.work replaces %s twice", k)
		}
		ms.workReplace[k] = nr
	}
	var files []*modfile.File
	paths := map[string]bool{}
	for _, u := range wf.Use {
		dir := u.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(wdir, dir)
		}
		m, f, err := readMain(filepath.Join(filepath.Clean(dir), "go.mod"))
		if err != nil {
			return err
		}
		if paths[m.Path] {
			return decline("go.work uses %s twice", m.Path)
		}
		paths[m.Path] = true
		if version.Compare("go"+m.GoVersion, "go"+wf.Go.Version) > 0 {
			return decline("%s needs go %s, go.work says %s", m.Path, m.GoVersion, wf.Go.Version)
		}
		if len(f.Exclude) > 0 {
			return decline("exclude in a workspace module")
		}
		if err := ms.readSums(filepath.Join(m.Dir, "go.sum")); err != nil {
			return err
		}
		ms.mains = append(ms.mains, m)
		files = append(files, f)
	}
	if len(ms.mains) == 0 {
		return decline("go.work uses no modules")
	}
	if err := ms.readSums(gowork + ".sum"); err != nil {
		return err
	}
	return ms.workspaceGraph(files)
}

type modVersion struct{ path, version string }

// How a module's requirements enter the workspace module graph.
const (
	asWorkspace = iota // all of them, each loaded by its own pruning
	asPruned           // only below a module whose graph is not pruned
	asUnpruned         // all of them, transitively
)

// workspaceGraph selects module versions as go's module graph does in
// workspace mode: the workspace modules' requirements, the requirements
// of those (all of them, transitively, below a module whose graph is not
// pruned), and again from every module whose selected version rose above
// a version required of it, until nothing changes. A module's selected
// version is the highest any loaded go.mod requires.
func (ms *moduleSet) workspaceGraph(files []*modfile.File) error {
	isMain := map[string]bool{}
	for _, m := range ms.mains {
		isMain[m.Path] = true
	}
	required := map[modVersion][]modVersion{}
	add := func(m modVersion, reqs []modVersion) {
		if _, ok := required[m]; ok {
			return
		}
		required[m] = reqs
		for _, r := range reqs {
			if isMain[r.path] {
				continue // a workspace module outranks every version
			}
			if v, ok := ms.selected[r.path]; !ok || semver.Compare(v, r.version) < 0 {
				ms.selected[r.path] = r.version
			}
		}
	}
	type key struct {
		m    modVersion
		mode int
	}
	loaded := map[key]bool{}
	var enqueue func(m modVersion, mode int) error
	enqueue = func(m modVersion, mode int) error {
		if loaded[key{m, mode}] {
			return nil
		}
		loaded[key{m, mode}] = true
		reqs, pruned, err := ms.summary(m)
		if err != nil {
			return err
		}
		add(m, reqs)
		next := asUnpruned
		switch {
		case mode == asWorkspace && pruned:
			next = asPruned
		case mode == asPruned && pruned:
			return nil
		}
		for _, r := range reqs {
			if err := enqueue(r, next); err != nil {
				return err
			}
		}
		return nil
	}
	for i, m := range ms.mains {
		var reqs []modVersion
		for _, r := range files[i].Require {
			reqs = append(reqs, modVersion{r.Mod.Path, r.Mod.Version})
		}
		mv := modVersion{m.Path, ""}
		add(mv, reqs)
		next := asPruned
		if version.Compare("go"+m.GoVersion, "go1.17") < 0 {
			next = asUnpruned
		}
		for _, r := range reqs {
			if err := enqueue(r, next); err != nil {
				return err
			}
		}
	}
	seen := map[modVersion]bool{}
	frontier := map[string]bool{}
	for _, m := range ms.mains {
		frontier[m.Path] = true
		seen[modVersion{m.Path, ""}] = true
	}
	for {
		var next []modVersion
		for p := range frontier {
			s := modVersion{p, ""}
			if !isMain[p] {
				s.version = ms.selected[p]
			}
			if !seen[s] {
				next = append(next, s)
				continue
			}
			for _, r := range required[s] {
				if isMain[r.path] {
					continue
				}
				t := modVersion{r.path, ms.selected[r.path]}
				if !seen[t] && semver.Compare(t.version, r.version) > 0 {
					next = append(next, t)
				}
			}
		}
		if len(next) == 0 {
			return nil
		}
		for _, s := range next {
			if seen[s] {
				continue
			}
			seen[s] = true
			frontier[s.path] = true
			if err := enqueue(s, asWorkspace); err != nil {
				return err
			}
		}
	}
}

// summary reads the requirements in the go.mod of m (of its replacement,
// when replaced), and whether its graph is pruned.
func (ms *moduleSet) summary(m modVersion) ([]modVersion, bool, error) {
	f, err := ms.modFile(m.path, m.version)
	if err != nil {
		return nil, false, err
	}
	if f.Go != nil && version.Compare("go"+f.Go.Version, ms.toolchain) > 0 {
		return nil, false, decline("%s needs go %s", m.path, f.Go.Version)
	}
	pruned := f.Go != nil && version.Compare("go"+f.Go.Version, "go1.17") >= 0
	var reqs []modVersion
	for _, r := range f.Require {
		reqs = append(reqs, modVersion{r.Mod.Path, r.Mod.Version})
	}
	return reqs, pruned, nil
}

// modFile reads the go.mod of path@v, or of its replacement.
func (ms *moduleSet) modFile(path, v string) (*modfile.File, error) {
	var gomod string
	r, replaced, err := ms.replacement(path, v)
	if err != nil {
		return nil, err
	}
	if replaced && r.New.Version == "" {
		gomod = filepath.Join(r.New.Path, "go.mod")
	} else {
		p, pv := path, v
		if replaced {
			p, pv = r.New.Path, r.New.Version
		}
		if !ms.sums[p+" "+pv+"/go.mod"] {
			return nil, decline("go.sum lacks %s %s/go.mod", p, pv)
		}
		ep, err := module.EscapePath(p)
		if err != nil {
			return nil, decline("module path %s: %v", p, err)
		}
		ev, err := module.EscapeVersion(pv)
		if err != nil {
			return nil, decline("module version %s: %v", pv, err)
		}
		gomod = filepath.Join(ms.modcache, "cache", "download", ep, "@v", ev+".mod")
	}
	data, err := os.ReadFile(gomod)
	if err != nil {
		return nil, decline("reading %s: %v", gomod, err)
	}
	f, err := modfile.ParseLax(gomod, data, nil)
	if err != nil {
		return nil, decline("%s: %v", gomod, err)
	}
	if !replaced && (f.Module == nil || f.Module.Mod.Path != path) {
		return nil, decline("%s does not declare module %s", gomod, path)
	}
	return f, nil
}

// replacement returns the replacement of path at version, if any, as go
// picks it: go.work's, else the last main module's in go.work's order. A
// main module replacing that exact version another way than an earlier
// one is an error go reports.
func (ms *moduleSet) replacement(path, v string) (modfile.Replace, bool, error) {
	if r, ok := lookupReplace(ms.workReplace, path, v); ok {
		return r, true, nil
	}
	var found modfile.Replace
	var root string
	for _, m := range ms.mains {
		r, ok := lookupReplace(m.replace, path, v)
		if !ok {
			continue
		}
		if root != "" && r.Old.Version != "" && found.New != r.New {
			return modfile.Replace{}, false, decline("conflicting replacements for %s@%s", path, v)
		}
		found, root = r, m.Dir
	}
	if root == "" {
		return modfile.Replace{}, false, nil
	}
	if found.New.Version == "" && !filepath.IsAbs(found.New.Path) {
		found.New.Path = filepath.Join(root, found.New.Path)
	}
	return found, true, nil
}

func lookupReplace(m map[string]modfile.Replace, path, v string) (modfile.Replace, bool) {
	if r, ok := m[path+"@"+v]; ok {
		return r, true
	}
	r, ok := m[path+"@"]
	return r, ok
}

// mainFor returns the main module whose tree holds dir without a nested
// go.mod in between.
func (ms *moduleSet) mainFor(dir string) *mainModule {
	var best *mainModule
	for _, m := range ms.mains {
		if within(dir, m.Dir) && (best == nil || len(m.Dir) > len(best.Dir)) {
			best = m
		}
	}
	if best == nil || nestedModule(dir, best.Dir) {
		return nil
	}
	return best
}

// locate finds the directory and module of the package imp outside the
// standard library.
func (ms *moduleSet) locate(imp string) (string, *Module, error) {
	type cand struct {
		dir string
		m   *Module
	}
	var cands []cand
	for _, m := range ms.mains {
		if imp != m.Path && !strings.HasPrefix(imp, m.Path+"/") {
			continue
		}
		dir := filepath.Join(m.Dir, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(imp, m.Path), "/")))
		if isGoDir(dir) && !nestedModule(dir, m.Dir) {
			mod := m.Module
			cands = append(cands, cand{dir, &mod})
		}
	}
	if ms.vendor {
		if m := ms.vendored[imp]; m != nil {
			cands = append(cands, cand{filepath.Join(ms.mains[0].Dir, "vendor", filepath.FromSlash(imp)), m})
		}
	} else {
		for prefix := imp; ; {
			if v, ok := ms.selected[prefix]; ok {
				modDir, m, err := ms.moduleDir(prefix, v)
				if err != nil {
					return "", nil, err
				}
				dir := filepath.Join(modDir, filepath.FromSlash(strings.TrimPrefix(strings.TrimPrefix(imp, prefix), "/")))
				if isGoDir(dir) {
					if nestedModule(dir, modDir) {
						return "", nil, decline("%s is in a nested module", imp)
					}
					cands = append(cands, cand{dir, m})
				}
			}
			i := strings.LastIndex(prefix, "/")
			if i < 0 {
				break
			}
			prefix = prefix[:i]
		}
	}
	switch len(cands) {
	case 0:
		return "", nil, decline("no module provides %s", imp)
	case 1:
		c := cands[0]
		if !ms.vendor && !c.m.Main {
			if err := ms.checkProvider(c.m); err != nil {
				return "", nil, err
			}
		}
		return c.dir, c.m, nil
	}
	return "", nil, decline("ambiguous import %s", imp)
}

// nestedModule reports whether a go.mod lies between dir and root.
func nestedModule(dir, root string) bool {
	for d := dir; d != root && len(d) > len(root); d = filepath.Dir(d) {
		if fi, err := os.Stat(filepath.Join(d, "go.mod")); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// moduleDir returns the directory of module path at version v and its
// record.
func (ms *moduleSet) moduleDir(path, v string) (string, *Module, error) {
	key := path + "@" + v
	ms.mu.Lock()
	if m := ms.records[key]; m != nil {
		ms.mu.Unlock()
		return m.Dir, m, nil
	}
	ms.mu.Unlock()
	m := &Module{Path: path, Version: v}
	r, ok, err := ms.replacement(path, v)
	if err != nil {
		return "", nil, err
	}
	if ok {
		if r.New.Version == "" {
			m.Dir = filepath.Clean(r.New.Path)
		} else {
			dir, err := ms.cached(r.New.Path, r.New.Version)
			if err != nil {
				return "", nil, err
			}
			m.Dir = dir
		}
	} else {
		dir, err := ms.cached(path, v)
		if err != nil {
			return "", nil, err
		}
		m.Dir = dir
	}
	f, err := ms.modFile(path, v)
	if err != nil {
		return "", nil, err
	}
	if f.Go != nil {
		m.GoVersion = f.Go.Version
	}
	ms.mu.Lock()
	if old := ms.records[key]; old != nil {
		m = old
	} else {
		ms.records[key] = m
	}
	ms.mu.Unlock()
	return m.Dir, m, nil
}

// cached returns the module cache directory of path@v, checking go.sum
// and that the module is extracted.
func (ms *moduleSet) cached(path, v string) (string, error) {
	if !ms.sums[path+" "+v] {
		return "", decline("go.sum lacks %s %s", path, v)
	}
	ep, err := module.EscapePath(path)
	if err != nil {
		return "", decline("module path %s: %v", path, err)
	}
	ev, err := module.EscapeVersion(v)
	if err != nil {
		return "", decline("module version %s: %v", v, err)
	}
	dir := filepath.Join(ms.modcache, ep+"@"+ev)
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", decline("%s@%s is not in the module cache", path, v)
	}
	if _, err := os.Stat(filepath.Join(ms.modcache, "cache", "download", ep, "@v", ev+".partial")); err == nil {
		return "", decline("%s@%s is partly extracted", path, v)
	}
	return dir, nil
}

// checkProvider checks a module that provides a package. With one main
// module, go trusts its go.mod only while no such module requires a newer
// version of a module go.mod requires; otherwise it loads the whole graph
// and could select other versions.
func (ms *moduleSet) checkProvider(m *Module) error {
	key := m.Path + "@" + m.Version
	ms.mu.Lock()
	if err, ok := ms.checked[key]; ok {
		ms.mu.Unlock()
		return err
	}
	ms.mu.Unlock()
	err := ms.spotCheck(m)
	ms.mu.Lock()
	ms.checked[key] = err
	ms.mu.Unlock()
	return err
}

func (ms *moduleSet) spotCheck(m *Module) error {
	f, err := ms.modFile(m.Path, m.Version)
	if err != nil {
		return err
	}
	if f.Go != nil && version.Compare("go"+f.Go.Version, ms.toolchain) > 0 {
		return decline("%s needs go %s", m.Path, f.Go.Version)
	}
	if ms.workspace {
		return nil
	}
	for _, r := range f.Require {
		if v, ok := ms.selected[r.Mod.Path]; ok && semver.Compare(v, r.Mod.Version) < 0 {
			return decline("%s requires %s %s, newer than go.mod's %s", m.Path, r.Mod.Path, r.Mod.Version, v)
		}
	}
	return nil
}

// readVendor reads vendor/modules.txt and declines when it disagrees with
// go.mod, which go treats as fatal.
func (ms *moduleSet) readVendor(f *modfile.File) error {
	data, err := os.ReadFile(filepath.Join(ms.mains[0].Dir, "vendor", "modules.txt"))
	if err != nil {
		return decline("reading vendor/modules.txt: %v", err)
	}
	ms.vendored = map[string]*Module{}
	explicit := map[string]string{}
	vendorReplace := map[string]string{}
	var cur *Module
	for line := range strings.SplitSeq(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, "# "):
			fs := strings.Fields(line[2:])
			cur = nil
			if len(fs) == 0 {
				continue
			}
			m := &Module{Path: fs[0]}
			rest := fs[1:]
			if len(rest) > 0 && rest[0] != "=>" {
				m.Version, rest = rest[0], rest[1:]
			}
			if len(rest) > 0 && rest[0] == "=>" {
				vendorReplace[m.Path+"@"+m.Version] = strings.Join(rest[1:], " ")
			}
			cur = m
		case strings.HasPrefix(line, "## "):
			if cur == nil {
				if strings.Contains(line, "workspace") {
					return decline("vendor/modules.txt of a workspace")
				}
				continue
			}
			for a := range strings.SplitSeq(line[3:], ";") {
				a = strings.TrimSpace(a)
				switch {
				case a == "explicit":
					explicit[cur.Path] = cur.Version
				case strings.HasPrefix(a, "go "):
					cur.GoVersion = strings.TrimPrefix(a, "go ")
				}
			}
		case line == "" || strings.HasPrefix(line, "#"):
		default:
			if cur == nil {
				return decline("vendor/modules.txt: package line outside a module")
			}
			ms.vendored[line] = cur
		}
	}
	for _, r := range f.Require {
		if explicit[r.Mod.Path] != r.Mod.Version {
			return decline("vendor/modules.txt is inconsistent with go.mod for %s", r.Mod.Path)
		}
	}
	if len(explicit) != len(ms.selected) {
		return decline("vendor/modules.txt lists explicit modules go.mod does not require")
	}
	for _, r := range f.Replace {
		k := r.Old.Path + "@" + r.Old.Version
		want := r.New.Path
		if r.New.Version != "" {
			want += " " + r.New.Version
		}
		if got, ok := vendorReplace[k]; ok && got != want {
			return decline("vendor/modules.txt replaces %s differently", k)
		}
	}
	return nil
}
