package cli

import (
	"cmp"
	"errors"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// lintWhole lints all of the modules that the patterns in whole name, and what the targets
// add to them. A module has no package when the target reaches others through it, as work
// does in a module that has none. It is then left out, unless nothing else is left to
// lint. It returns the patterns that it linted.
func lintWhole(o engine.Options, whole, targets []string) (*engine.Result, []string, error) {
	for {
		o.Patterns = slices.Clone(whole)
		for _, p := range targets {
			if !slices.Contains(o.Patterns, p) {
				o.Patterns = append(o.Patterns, p)
			}
		}
		res, err := engine.Run(o)
		none, ok := errors.AsType[*engine.UsageError](err)
		if !ok {
			return res, o.Patterns, err
		}
		left := slices.DeleteFunc(slices.Clone(whole), func(p string) bool { return names(none.Patterns, p) && !names(targets, p) })
		if len(left) == len(whole) || len(left)+len(targets) == 0 {
			return nil, o.Patterns, err
		}
		whole = left
	}
}

// linted lists the directories of the modules that the run lints packages of.
func (b *changedBaseline) linted() []string {
	return slices.DeleteFunc(slices.Clone(b.now.ModuleDirs), func(module string) bool {
		_, ok := b.now.ModuleConfigs[module]
		return !ok
	})
}

// lintedAbove returns the nearest of linted that a directory is in, or "".
func (b *changedBaseline) lintedAbove(dir string) string {
	in := ""
	for _, module := range b.linted() {
		if pathname.Within(module, dir) && len(module) > len(in) {
			in = module
		}
	}
	return in
}

// addedModules returns the directories that the change gave a go.mod.
func (b *changedBaseline) addedModules(repo *changed.Repo, ref changed.Reference, diff *changed.Diff) []string {
	return b.modulesOf(repo, diff.Changed(), func(name, dir string) bool { return load.IsModuleRoot(dir) && !repo.Has(ref, name) })
}

// changedModules returns those of modules in which the change added, edited or removed a
// file that a run there would read.
func changedModules(repo *changed.Repo, diff *changed.Diff, modules []string) []string {
	if len(modules) == 0 {
		return nil
	}
	removed := map[string]bool{}
	for _, name := range diff.Removed() {
		removed[name] = true
	}
	names := diff.Changed()
	for _, name := range names { // Removed has the edited ones too
		delete(removed, name)
	}
	in := func(dir string) (string, bool) {
		for at := dir; ; at = path.Dir(at) {
			root := filepath.Join(repo.Root, filepath.FromSlash(at))
			if load.IsModuleRoot(root) {
				return at, !load.IgnoredByGoMod(root, filepath.Join(repo.Root, filepath.FromSlash(dir)))
			}
			// The files that are left of a removed module are in the one above now.
			if _, err := os.Stat(root); err != nil && removed[path.Join(at, "go.mod")] {
				return "", false
			}
			if at == "." || load.SkippedDir(path.Base(at)) {
				return "", false
			}
		}
	}
	dirs, touched := map[string]bool{}, map[string]bool{}
	for _, name := range slices.AppendSeq(names, maps.Keys(removed)) {
		dir, base := path.Split(name)
		if dir = path.Clean(dir); dirs[dir] || base != "go.mod" && (load.SkippedDir(base) || !strings.HasSuffix(base, ".go") && !report.IsAssembly(base)) {
			continue
		}
		dirs[dir] = true
		if module, ok := in(dir); ok {
			touched[module] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(modules), func(m string) bool {
		name, ok := repo.Rel(filepath.Join(pathname.Real(m), "go.mod"))
		return !ok || !touched[path.Dir(name)]
	})
}

// modulesOf returns the directories of the go.mod files among names that want
// holds for, as the run spells them, one above others first.
func (b *changedBaseline) modulesOf(repo *changed.Repo, names []string, want func(name, dir string) bool) []string {
	var out []string
	for _, name := range names {
		if path.Base(name) != "go.mod" {
			continue
		}
		if dir := b.spelled(repo, filepath.Join(repo.Root, filepath.FromSlash(path.Dir(name)))); want(name, dir) {
			out = append(out, dir)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(len(a)-len(b), cmp.Compare(a, b)) })
	return out
}

// spelled returns a directory of the repository as the run spells its modules.
func (b *changedBaseline) spelled(repo *changed.Repo, dir string) string {
	at := dir
	for _, module := range b.now.ModuleDirs {
		// Rel resolves the links above a file, not one that is the directory.
		name, ok := repo.Rel(pathname.Real(module))
		if !ok {
			continue
		}
		if rel, ok := pathname.Below(filepath.Join(repo.Root, filepath.FromSlash(name)), dir); ok {
			return filepath.Join(module, rel)
		}
		// A link above the module can have a name that the repository has too.
		if root, ok := strings.CutSuffix(module, string(filepath.Separator)+filepath.FromSlash(name)); ok && pathname.Same(root, repo.Root) {
			if rel, err := filepath.Rel(repo.Root, dir); err == nil {
				at = filepath.Join(root, rel)
			}
		}
	}
	return at
}

// nestedIn reports whether a directory below that of a module is in another one
// that is none of except.
func nestedIn(module, dir string, except ...string) bool {
	for ; len(dir) > len(module) && pathname.Within(module, dir); dir = filepath.Dir(dir) {
		if load.IsModuleRoot(dir) && !slices.Contains(except, dir) {
			return true
		}
	}
	return false
}
