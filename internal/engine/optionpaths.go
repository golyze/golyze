package engine

import (
	"cmp"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/rename"
)

// resolvePaths returns the options with the check's path options resolved
// against dir.
func resolvePaths(chk *linters.Check, opts map[string]any, dir string) map[string]any {
	if dir == "" {
		return opts
	}
	out := maps.Clone(opts)
	for k, v := range opts {
		o, _ := chk.Option(k)
		if o.Resolve != nil {
			out[k] = o.Resolve(v, dir)
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		paths := optionPaths(o, s)
		if paths == nil {
			continue
		}
		for i, p := range paths {
			switch {
			case p == "":
			case filepath.IsAbs(p):
				paths[i] = filepath.Clean(p)
			default:
				paths[i] = filepath.Join(dir, p)
			}
		}
		out[k] = strings.Join(paths, ",")
	}
	return out
}

// optionPaths lists the paths in the value of an option, nil for one that
// holds none.
func optionPaths(o linters.Option, value string) []string {
	switch {
	case o.Path:
		return []string{value}
	case o.Globs:
		paths := strings.Split(value, ",")
		for i, p := range paths {
			paths[i] = strings.TrimSpace(p) // as go-critic does
		}
		return paths
	}
	return nil
}

// checkPaths returns an error when an option of a golyze.yaml in dir names a
// file that is not of the same repository.
func checkPaths(chk *linters.Check, opts map[string]any, dir string) error {
	resolved := resolvePaths(chk, opts, dir)
	for _, name := range slices.Sorted(maps.Keys(resolved)) {
		s, ok := resolved[name].(string)
		if !ok {
			continue
		}
		o, _ := chk.Option(name)
		for _, p := range optionPaths(o, s) {
			if p == "" {
				continue
			}
			top := repositoryOf(dir)
			ok := ofRepository(top, p)
			if ok && o.Globs {
				found, _ := filepath.Glob(p) // the linter tells of a bad pattern
				ok = !slices.ContainsFunc(found, func(file string) bool { return !ofRepository(top, file) })
			}
			if !ok {
				return fmt.Errorf("%s: the option %q cannot name %s: it takes files in %s, apart from .git", chk.ID(), name, p, top)
			}
		}
	}
	return nil
}

// repositoryOf returns the git repository that a directory is in. Without one
// it is the module, and without that the directory.
func repositoryOf(dir string) string {
	// The parents of a link are not those of the directory.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if top, err := rename.Top(dir); err == nil {
		return top
	}
	return cmp.Or(load.ModuleRoot(dir), dir)
}

// ofRepository reports whether a file, or what a link there leads to, is in
// the repository at top and not in a .git directory.
func ofRepository(top, file string) bool {
	// What is not there yet can still be below a link.
	for at := file; at != filepath.Dir(at); at = filepath.Dir(at) {
		if real, err := filepath.EvalSymlinks(at); err == nil {
			file = real + strings.TrimPrefix(file, at)
			break
		}
	}
	rel, err := filepath.Rel(top, file)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	return !slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), func(name string) bool { return strings.EqualFold(name, ".git") })
}
