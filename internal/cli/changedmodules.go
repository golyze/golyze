package cli

import (
	"cmp"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/load"
)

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
		if isBelow(module, dir) && len(module) > len(in) {
			in = module
		}
	}
	return in
}

// addedModules returns the directories that the change gave a go.mod.
func (b *changedBaseline) addedModules(repo *changed.Repo, ref changed.Reference, diff *changed.Diff) []string {
	return b.modulesOf(repo, diff.Changed(), func(name, dir string) bool { return load.IsModuleRoot(dir) && !repo.Has(ref, name) })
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
		name, ok := repo.Rel(real(module))
		if !ok {
			continue
		}
		if rel, err := filepath.Rel(filepath.Join(repo.Root, filepath.FromSlash(name)), dir); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(module, rel)
		}
		// A link above the module can have a name that the repository has too.
		if root, ok := strings.CutSuffix(module, string(filepath.Separator)+filepath.FromSlash(name)); ok && sameFile(root, repo.Root) {
			if rel, err := filepath.Rel(repo.Root, dir); err == nil {
				at = filepath.Join(root, rel)
			}
		}
	}
	return at
}

func isBelow(dir, name string) bool {
	rel, err := filepath.Rel(dir, name)
	return err == nil && filepath.IsLocal(rel)
}

// nestedIn reports whether a directory below that of a module is in another one
// that is none of except.
func nestedIn(module, dir string, except ...string) bool {
	for ; len(dir) > len(module) && isBelow(module, dir); dir = filepath.Dir(dir) {
		if load.IsModuleRoot(dir) && !slices.Contains(except, dir) {
			return true
		}
	}
	return false
}
