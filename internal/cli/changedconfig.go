package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// moduleFindings are the findings about the configurations of a module.
type moduleFindings struct {
	module string
	// around are the directories of the records around that of the module.
	around []string
	found  []engine.ConfigFinding
}

// configFindings returns, of the working tree, the findings about the
// configurations that the targets have files of.
func (b *changedBaseline) configFindings(o engine.Options, targets *engine.Targets) ([]moduleFindings, error) {
	var out []moduleFindings
	for _, module := range b.now.ModuleDirs {
		record := b.records[module]
		if record == nil {
			var err error
			if record, err = baseline.Load(module); err != nil {
				return nil, &engine.ConfigError{Err: err}
			}
		}
		if err := record.LookAround(b.now.Packages[module]); err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		found, err := engine.ConfigFindings(o, module, b.now.ModuleConfigs[module], record)
		if err != nil {
			return nil, err
		}
		var covered []engine.ConfigFinding
		for _, f := range found {
			below, concerns := module, func(file string) bool { return b.moduleOf(file) == module }
			if f.Change != nil && !f.Change.Gone && o.Config == nil {
				path := filepath.Join(module, filepath.FromSlash(f.Change.File))
				if dir := filepath.Dir(path); len(dir) > len(below) {
					below = dir
				}
				concerns = func(file string) bool {
					return b.moduleOf(file) == module && o.Configs.Path(filepath.Dir(file)) == path
				}
			}
			if ok, err := covers(targets, b.now.Files, below, concerns); err != nil {
				return nil, err
			} else if ok {
				covered = append(covered, f)
			}
		}
		if len(covered) > 0 {
			out = append(out, moduleFindings{module, record.AroundRoots(), covered})
		}
	}
	return out, nil
}

// covers reports whether the targets, if there are any, cover one of the Go
// files below dir that a finding concerns.
func covers(targets *engine.Targets, linted []string, dir string, concerns func(file string) bool) (bool, error) {
	if len(targets.Patterns()) == 0 {
		return true, nil
	}
	covered := false
	try := func(file string) (err error) {
		if !covered && filepath.Ext(file) == ".go" && concerns(file) {
			covered, err = targets.CoversFile(file)
		}
		return err
	}
	for _, file := range linted {
		if err := try(file); covered || err != nil {
			return covered, err
		}
	}
	// The configuration can be why a file was not linted.
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if covered {
			return fs.SkipAll
		}
		if err != nil || d.IsDir() {
			return nil // what cannot be read was not linted either
		}
		return try(path)
	})
	return covered, err
}

// moduleOf returns the directory of the module that a file is in, or "".
func (b *changedBaseline) moduleOf(file string) string {
	in := ""
	for _, dir := range b.now.ModuleDirs {
		if rel, err := filepath.Rel(dir, file); err == nil && filepath.IsLocal(rel) && len(dir) > len(in) {
			in = dir
		}
	}
	return in
}

// divideConfigs tells which findings about configurations the change made: those
// that the configurations and the record from before it do not give.
func (b *changedBaseline) divideConfigs(o engine.Options, now []moduleFindings, repo *changed.Repo, tree *changed.Tree, moduleBefore func(string) (string, error)) (added, existing []moduleFindings, err error) {
	for _, m := range now {
		from, err := moduleBefore(m.module)
		if err != nil {
			return nil, nil, err
		}
		before := (&olderModule{o, repo, tree, m.module, tree.Path(from)}).findings(b.now.ModuleConfigs[m.module], m.around)
		news, olds := moduleFindings{module: m.module}, moduleFindings{module: m.module}
		for _, f := range m.found {
			if slices.ContainsFunc(before, f.Same) {
				olds.found = append(olds.found, f)
			} else {
				news.found = append(news.found, f)
			}
		}
		added, existing = append(added, news), append(existing, olds)
	}
	return added, existing, nil
}

// olderModule is a module of the working tree as it was before the change.
type olderModule struct {
	o    engine.Options // of the working tree
	repo *changed.Repo
	tree *changed.Tree
	// now is its directory in the working tree, and dir in tree.
	now, dir string
}

// findings are those about the configurations of the module, which now are at
// paths, with the records around it that are now in the directories around. There
// are none when something cannot be read, or the module is new, so that what
// there is now counts as new.
func (m *olderModule) findings(paths, around []string) []engine.ConfigFinding {
	if !m.hasGoMod(m.dir) {
		return nil
	}
	record, err := baseline.Load(m.dir)
	if err != nil {
		return nil
	}
	var roots []string
	for _, root := range around {
		if _, ok := m.repo.Rel(root); ok {
			root = m.tree.Path(root)
		}
		if !m.separate(root) {
			roots = append(roots, root)
		}
	}
	if err := record.TakeAround(roots); err != nil {
		return nil
	}
	then := engine.Options{Dir: m.dir, Configs: config.NearestIn(m.tree.Outside, engine.Presets)}
	var were []string
	for _, path := range paths {
		if path = m.path(path); then.Configs.Exists(path) && !m.separate(filepath.Dir(path)) {
			were = append(were, path)
		}
	}
	if m.o.Config != nil {
		then.Config = m.o.Config
		if len(were) > 0 {
			if then.Config, err = then.Configs.File(were[0]); err != nil {
				return nil
			}
		}
	}
	found, err := engine.ConfigFindings(then, m.dir, were, record)
	if err != nil {
		return nil
	}
	return found
}

// path returns where the tree has a configuration of the module. The module can
// have been elsewhere, and what is in it with it.
func (m *olderModule) path(now string) string {
	if !filepath.IsAbs(now) {
		now = filepath.Join(m.o.Dir, now)
	}
	if rel, err := filepath.Rel(m.now, now); err == nil && filepath.IsLocal(rel) {
		return filepath.Join(m.dir, rel)
	}
	if _, ok := m.repo.Rel(now); !ok {
		if real, err := filepath.EvalSymlinks(filepath.Dir(now)); err == nil {
			now = filepath.Join(real, filepath.Base(now))
		}
	}
	return m.tree.Path(now)
}

// separate reports whether a directory below that of the module was in another
// module.
func (m *olderModule) separate(root string) bool {
	if rel, err := filepath.Rel(m.dir, root); err != nil || !filepath.IsLocal(rel) {
		return false
	}
	for ; len(root) > len(m.dir); root = filepath.Dir(root) {
		if m.hasGoMod(root) {
			return true
		}
	}
	return false
}

func (m *olderModule) hasGoMod(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil
}

func issuesOf(modules []moduleFindings) []report.Issue {
	var out []report.Issue
	for _, m := range modules {
		for _, f := range m.found {
			out = append(out, f.Issue)
		}
	}
	return out
}

// withoutRecord reports whether the change made one of the findings that a
// module has no record, which then stands for those about its suppressions too.
func withoutRecord(added []moduleFindings, module, level string) bool {
	return slices.ContainsFunc(added, func(m moduleFindings) bool {
		return m.module == module && slices.ContainsFunc(m.found, func(f engine.ConfigFinding) bool {
			return f.Rule == linters.MissingBaseline && engine.AtLeast(f.Level, level)
		})
	})
}
