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
			out = append(out, moduleFindings{module, covered})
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
		// A file outside the repository is as it was.
		var paths, outside []string
		for _, path := range b.now.ModuleConfigs[m.module] {
			if !filepath.IsAbs(path) {
				path = filepath.Join(o.Dir, path)
			}
			if _, ok := repo.Rel(path); ok {
				paths = append(paths, path)
			} else {
				outside = append(outside, path)
			}
		}
		before := findingsBefore(o, m.module, tree.Path(from), paths, outside, tree)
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

// findingsBefore are the findings about the configurations of a module, now at
// paths and, out of the repository, at outside, as they were in tree, where the
// module is in dir. There are none when something cannot be read there, or the
// module is new, so that what there is now counts as new.
func findingsBefore(o engine.Options, module, dir string, paths, outside []string, tree *changed.Tree) []engine.ConfigFinding {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return nil
	}
	record, err := baseline.Load(dir)
	if err != nil {
		return nil
	}
	var were []string
	for _, path := range paths {
		// The module can have been elsewhere, and what is in it with it.
		if rel, err := filepath.Rel(module, path); err == nil && filepath.IsLocal(rel) {
			path = filepath.Join(dir, rel)
		} else {
			path = tree.Path(path)
		}
		if config.Exists(path) {
			were = append(were, path)
		}
	}
	then := engine.Options{Dir: dir, Config: o.Config, Configs: config.Nearest(engine.Presets)}
	if o.Config != nil && len(were) > 0 {
		if then.Config, err = config.Load(were[0], engine.Presets); err != nil {
			return nil
		}
	}
	found, err := engine.ConfigFindings(then, dir, were, record)
	if err != nil || len(outside) == 0 {
		return found
	}
	more, err := engine.ConfigFindings(o, module, outside, record)
	if err != nil {
		return nil
	}
	// What this one says is gone, is so now.
	return append(found, slices.DeleteFunc(more, func(f engine.ConfigFinding) bool { return f.Change != nil && f.Change.Gone })...)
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
