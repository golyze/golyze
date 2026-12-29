package load

import (
	"path/filepath"
	"strings"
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
