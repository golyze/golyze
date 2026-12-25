package engine

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// OtherModules returns the directories of the modules that a run of args in dir
// does not lint, though a `...` target among them would cover their directory
// without its go.mod. mains are the directories of the modules that go lints.
func OtherModules(dir string, args, mains []string) []string {
	if len(args) == 0 {
		args = []string{"./..."}
	}
	main := map[string]bool{}
	for _, m := range mains {
		main[real(m)] = true
	}
	left := caches()
	found := map[string]bool{}
	for _, pattern := range args {
		if !strings.Contains(pattern, "...") {
			continue
		}
		// The own lister reads a bare "..." as "./...".
		if pattern == "..." {
			pattern = "./..."
		}
		// add takes the modules below start whose names the pattern matches,
		// where name says what go would call one.
		add := func(start, root, pattern string, name func(module string) string) {
			matches := patternRegexp(pattern).MatchString
			walkModule(start, root, main, left, func(module string) {
				if matches(name(module)) {
					found[module] = true
				}
			})
		}
		if isDirPattern(pattern) {
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(dir, pattern)
			}
			from := startOf(pattern)
			start := real(from)
			add(start, load.ModuleRoot(start), filepath.ToSlash(start+pattern[len(from):]), filepath.ToSlash)
			continue
		}
		// Of import paths, a module holds those below its own.
		for _, m := range mains {
			data, err := os.ReadFile(filepath.Join(m, "go.mod"))
			if err != nil || modfile.ModulePath(data) == "" {
				continue
			}
			start := real(m)
			add(start, start, pattern, func(module string) string {
				rel, _ := filepath.Rel(start, module)
				return path.Join(modfile.ModulePath(data), filepath.ToSlash(rel))
			})
		}
	}
	var out []string
	here := real(dir)
	for module := range found {
		// Under the spelling of dir, which the other paths of a run follow.
		if rel, err := filepath.Rel(here, module); err == nil {
			module = filepath.Join(dir, rel)
		}
		out = append(out, module)
	}
	slices.Sort(out)
	return out
}

// real returns p without symbolic links, or p when it cannot be read.
func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// caches are the directories of golyze's cache and of go's. One in a module has
// modules of its own, those of golyze's Go rules or of go.
func caches() map[string]bool {
	out := map[string]bool{}
	for _, s := range []string{cache.DefaultDir(), os.Getenv("GOMODCACHE")} {
		if s != "" {
			out[real(s)] = true
		}
	}
	return out
}

// ConfigsBelow lists the configuration files in dir and below, where a run that
// starts in dir finds those of Go files. It goes into other modules too: go
// lints those of a workspace when a target names them.
func ConfigsBelow(dir string) []string {
	here, left := real(dir), caches()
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

// walkModule calls other for each module below start that is none of main,
// leaving out what a pattern of the module in root leaves out.
func walkModule(start, root string, main, left map[string]bool, other func(string)) {
	ignored := load.Ignores(root)
	// What cannot be read, go reports when it lints.
	_ = filepath.WalkDir(start, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || !d.IsDir():
			return nil
		case p == start:
			return nil
		case load.SkippedDir(d.Name()) || ignored(p) || left[p]:
			return filepath.SkipDir
		case !load.IsModuleRoot(p):
			return nil
		case main[p]:
			// A module of the workspace has ignore directives of its own.
			walkModule(p, p, main, left, other)
		default:
			other(p)
		}
		return filepath.SkipDir
	})
}
