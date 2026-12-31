package load

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/mod/module"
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

// NotDownloaded returns a module of in.Required that the module cache lacks and that a
// package which go did not find can be in, or "". What go says of such a package holds
// for one run: go tries to download the module again in the next.
func (g *Graph) NotDownloaded(in ModuleInputs) string {
	for _, p := range g.Packages {
		if p.Dir != "" || p.Standard || len(p.Errors) == 0 {
			continue
		}
		for _, m := range in.Required {
			if rest, ok := strings.CutPrefix(p.PkgPath, m.Path); ok && (rest == "" || strings.HasPrefix(rest, "/")) && !g.ModCache().has(m) && !in.local(m.Path) {
				return m.String()
			}
		}
	}
	return ""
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

func (in *ModuleInputs) local(path string) bool {
	for _, m := range in.Modules {
		if m.Path == path {
			return true
		}
	}
	return false
}
