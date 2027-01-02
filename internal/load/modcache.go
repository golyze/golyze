package load

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

// ModCache is the directory of go's module cache, or "" when it is not known. No file
// in it changes. That a module has a version does not tell the same: one that a
// directory replaces and one in a vendor directory have a version too.
type ModCache string

// ModCacheOf returns the module cache of an environment of go, which can write its
// path with a slash at the end.
func ModCacheOf(env map[string]string) ModCache {
	if dir := env["GOMODCACHE"]; dir != "" {
		return ModCache(filepath.Clean(dir))
	}
	return ""
}

// ModCache returns the module cache that the packages were listed with.
func (g *Graph) ModCache() ModCache { return ModCacheOf(g.GoEnv) }

// Holds reports whether path is in the module cache.
func (c ModCache) Holds(path string) bool {
	return c != "" && strings.HasPrefix(path, string(c)+string(filepath.Separator))
}

// Immutable reports a package whose files cannot change without its identity
// changing: the standard library of one toolchain, and modules in the module cache.
func (c ModCache) Immutable(p *Package) bool {
	return p.Standard || p.Module != nil && c.Holds(p.Dir)
}

// Gone returns a directory with immutable packages of g that is not there any more, or
// "". Nothing else tells: golyze does not look at their files again, and would type-check
// and analyze without them. It looks at modules and not into them, as go does before it
// downloads one.
func (g *Graph) Gone() string {
	modcache, seen := g.ModCache(), map[string]bool{"": true}
	for _, p := range g.Packages {
		if !modcache.Immutable(p) {
			continue
		}
		dir := g.GoEnv["GOROOT"]
		if !p.Standard {
			dir = p.Module.Dir
		}
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if _, err := os.Stat(dir); err != nil {
			return dir
		}
	}
	return ""
}

// NotDownloaded returns a module that the module cache lacks and that a package which go
// did not find can be in, or "". What go says of such a package holds for one run: go
// tries to download the module again in the next.
func (g *Graph) NotDownloaded(in ModuleInputs) string {
	for _, p := range g.Packages {
		if p.notFound() {
			if m := cmp.Or(p.undownloaded, in.lacking(g.ModCache(), p.PkgPath)); m != "" && !modfile.IsDirectoryPath(m) {
				return m
			}
		}
	}
	return ""
}

func (p *Package) notFound() bool { return p.Dir == "" && !p.Standard && len(p.Errors) > 0 }

// inTheCode are the errors of go about what go.mod, go.sum or the vendor directory lacks,
// which is the same on every machine.
var inTheCode = []string{"missing go.sum entry", "cannot find module providing package", "no required module provides package"}

// undownloadedFrom returns the module of a package that is notFound, as path@version, when
// go could not download it, or "". Of a module that a replace directive takes from a
// directory without a go.mod file, as when nobody checked it out, it is that directory.
func (p *Package) undownloadedFrom(in ModuleInputs, cache ModCache) string {
	if slices.ContainsFunc(inTheCode, func(s string) bool { return strings.Contains(p.Errors[0], s) }) {
		return ""
	}
	// go names the module only for some reasons. In a workspace, it can be another version
	// than the one that the package is taken from: go needs the go.mod file of each.
	if named, _, ok := strings.Cut(p.Errors[0], ": "); ok {
		path, version, _ := strings.Cut(named, "@")
		version, _, _ = strings.Cut(version, " ") // (replaced by …)
		m := in.replacement(module.Version{Path: path, Version: version})
		if semver.IsValid(m.Version) && !cache.has(m) {
			return m.String()
		}
		if modfile.IsDirectoryPath(m.Path) && slices.ContainsFunc(in.Modules, func(l LocalModule) bool {
			return l.Path == path && !IsModuleRoot(l.Dir)
		}) {
			return m.Path
		}
	}
	return in.lacking(cache, p.PkgPath)
}

// lacking returns the required module that the module cache lacks and that a package can
// be in, as path@version, or "". Of several, it is the one with the longest path.
func (in *ModuleInputs) lacking(cache ModCache, pkg string) string {
	// The modules of a workspace can require several versions, of which go takes the highest.
	versions := map[string]string{}
	for _, m := range in.Required {
		if rest, ok := strings.CutPrefix(pkg, m.Path); ok && (rest == "" || strings.HasPrefix(rest, "/")) && semver.Compare(m.Version, versions[m.Path]) > 0 {
			versions[m.Path] = m.Version
		}
	}
	found := module.Version{}
	for path, version := range versions {
		if m := in.replacement(module.Version{Path: path, Version: version}); m.Version != "" && len(path) > len(found.Path) && !cache.has(m) {
			found = module.Version{Path: path, Version: version}
		}
	}
	if found.Path == "" {
		return ""
	}
	return in.replacement(found).String()
}

// replacement returns the module that go takes for a required one. It has no version when
// that is a directory.
func (in *ModuleInputs) replacement(m module.Version) module.Version {
	for _, r := range in.Replaced {
		if r.Old.Path == m.Path && cmp.Or(r.Old.Version, m.Version) == m.Version {
			return r.New
		}
	}
	return m
}

func (c ModCache) has(m module.Version) bool {
	path, err := module.EscapePath(m.Path)
	if err != nil {
		return false
	}
	version, err := module.EscapeVersion(m.Version)
	if err != nil {
		return false
	}
	return isDir(filepath.Join(string(c), filepath.FromSlash(path)+"@"+version))
}
