package cli

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/rename"
)

// renamedRules are the new IDs of the rules that a change renamed. The state before
// the change is read with them, or everything about such a rule would be new.
type renamedRules struct {
	options engine.Options
	rules   []changed.RenamedRule
	// byModule is for the record of a module, and byConfig, by the real path of a
	// configuration, for the comments of its files.
	byModule map[string]baseline.Renames
	byConfig map[string]map[string]string
}

// renamedSince takes the renames from what the change did to the files of the rules.
func (b *changedBaseline) renamedSince(o engine.Options, repo *changed.Repo, ref changed.Reference, diff *changed.Diff) (*renamedRules, error) {
	rules, err := repo.RenamedRules(ref, diff)
	if err != nil {
		return nil, err
	}
	out := &renamedRules{o, rules, map[string]baseline.Renames{}, map[string]map[string]string{}}
	for _, module := range b.linted() {
		all := baseline.Renames{}
		for _, path := range b.now.ModuleConfigs[module] {
			more, err := out.seenBy(all, module, path)
			if err != nil {
				return nil, err
			}
			all = all.With(more)
		}
		out.byModule[module] = all
		for _, path := range b.now.ModuleConfigs[module] {
			if _, err := out.idsFor(module, path); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// seenBy returns the renames of the rules that a configuration sees, but for those
// that are in all. The rule that it still has under an old ID is another one, and
// keeps it.
func (r *renamedRules) seenBy(all baseline.Renames, module, path string) (baseline.Renames, error) {
	c, err := r.options.Configs.File(path)
	if err != nil {
		return nil, &engine.ConfigError{Err: err}
	}
	name, out := engine.ConfigName(r.options, module, path), baseline.Renames{}
	for _, rule := range r.rules {
		old := "local/" + rule.Old
		key := baseline.ScopedID(name, old)
		if _, told := all[key]; told {
			continue
		}
		if slices.Contains(c.IDs(), old) {
			out[key] = old
			continue
		}
		// A key leads on to the next one, so a rule that got the old ID of another one
		// would be read as that one, or a swap lead back.
		next := slices.ContainsFunc(r.rules, func(other changed.RenamedRule) bool {
			return other.Dir == rule.Dir && other.Old == rule.New && !slices.Contains(c.IDs(), "local/"+rule.New)
		})
		// The key without a configuration can be from the rename of another rule.
		if !next && slices.ContainsFunc(c.RuleDirs, func(dir string) bool { return pathname.Same(dir, rule.Dir) }) {
			out[key] = "local/" + rule.New
		}
	}
	return out, nil
}

// idsFor returns the new IDs for the comments of the files of a configuration.
func (r *renamedRules) idsFor(module, path string) (map[string]string, error) {
	all := r.byModule[module]
	more, err := r.seenBy(all, module, path)
	if err != nil {
		return nil, err
	}
	key := pathname.RealParent(path)
	ids := all.With(more).IDsOf(engine.ConfigName(r.options, module, path))
	if len(ids) > 0 {
		// Several modules can have the configuration.
		if r.byConfig[key] == nil {
			r.byConfig[key] = map[string]string{}
		}
		maps.Copy(r.byConfig[key], ids)
	}
	return r.byConfig[key], nil
}

// text returns a file, by its name at the reference, with the new IDs.
func (r *renamedRules) text(repo *changed.Repo, ref changed.Reference, diff *changed.Diff) func(name string, data []byte) []byte {
	known := map[string]map[string]string{}
	places := sync.OnceValues(func() (*changed.Places, error) { return repo.PlacesNow(ref, diff, nil) })
	return func(name string, data []byte) []byte {
		now := filepath.Join(repo.Root, filepath.FromSlash(diff.Now(name)))
		dir := filepath.Dir(now)
		// A moved file that git takes for a removed one and a new one, as when a new ID
		// changes most of a short file, has the configuration of where it went.
		if _, err := os.Lstat(now); err != nil && len(r.rules) > 0 {
			if p, err := places(); err == nil {
				dir = movedTo(p, dir)
			}
		}
		path := r.options.Configs.Path(dir)
		if path == "" {
			return data
		}
		ids, ok := known[path]
		if !ok {
			// No loaded package has the configuration when the build leaves out all of
			// its files.
			in := ""
			for module := range r.byModule {
				if pathname.Within(filepath.Dir(pathname.RealParent(filepath.Join(module, "go.mod"))), dir) && len(module) > len(in) {
					in = module
				}
			}
			if in != "" {
				ids, _ = r.idsFor(in, path) // a broken configuration names no rule
			}
			known[path] = ids
		}
		return rename.Comments(data, ids)
	}
}

// movedTo returns where the change took a directory, with its package or its module.
func movedTo(places *changed.Places, dir string) string {
	if to := places.Packages[dir]; to != "" {
		return to
	}
	for above := dir; above != filepath.Dir(above); above = filepath.Dir(above) {
		if to := places.Modules[above]; to != "" {
			rel, err := filepath.Rel(above, dir)
			if err == nil {
				return filepath.Join(to, rel)
			}
		}
	}
	return dir
}
