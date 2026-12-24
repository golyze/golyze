package cli

import (
	"cmp"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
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
	rules := b.now.RuleReader()
	for _, module := range b.linted() {
		record, err := b.recordOf(module)
		if err != nil {
			return nil, err
		}
		found, err := engine.ConfigFindings(o, module, b.now.ModuleConfigs[module], record, rules)
		if err != nil {
			return nil, err
		}
		var covered []engine.ConfigFinding
		for _, f := range found {
			below, concerns := module, func(file string) bool { return b.moduleOf(file) == module }
			// Every package of the module has its go.mod, with what applies to that.
			if name := f.Config(); name != "" && name != baseline.GoMod && o.Config == nil &&
				o.Configs.GoModPath(module) != filepath.Join(module, filepath.FromSlash(name)) {
				path := filepath.Join(module, filepath.FromSlash(name))
				if dir := filepath.Dir(path); len(dir) > len(below) {
					below = dir
				}
				concerns = func(file string) bool {
					return b.moduleOf(file) == module && o.Configs.Path(filepath.Dir(file)) == path
				}
			}
			// Named, the file of a rule stands for what is linted with it.
			ofRule := f.Part != nil && len(targets.Patterns()) > 0 && targets.NamesUnlinted(filepath.Join(f.Part.Dir, ".golyze"))
			if ok, err := covers(targets, b.now.Files, below, concerns); err != nil {
				return nil, err
			} else if ok || ofRule {
				covered = append(covered, f)
			}
		}
		if len(covered) > 0 {
			out = append(out, moduleFindings{module, record.AroundDirs(), covered})
		}
	}
	return out, nil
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
		if isBelow(module, dir) && len(module) > len(in) {
			in = module
		}
	}
	return in
}

// recordOf returns the record of a module, with those around it.
func (b *changedBaseline) recordOf(module string) (*baseline.Record, error) {
	record, err := baseline.Load(module)
	if err == nil {
		err = record.LookAround(b.now.Packages[module])
	}
	if err != nil {
		return nil, &engine.ConfigError{Err: err}
	}
	return record, nil
}

// newModules returns the findings about the modules that the change added in
// directories that a record covers, and that have none themselves. The run lints
// nothing of them, so without this their files would leave without a word.
func (b *changedBaseline) newModules(o engine.Options, targets *engine.Targets, repo *changed.Repo, ref changed.Reference, diff *changed.Diff) ([]report.Issue, error) {
	added := b.addedModules(repo, ref, diff)
	// The patterns go by where the files were.
	targets = targets.Joining(added)
	var out []report.Issue
	var reported []string
	for _, dir := range added {
		module := b.lintedAbove(dir)
		// Files that were in another module before did not leave this one.
		if module == "" || module == dir || nestedIn(module, filepath.Dir(dir), added...) || !targets.LooksInto(module, dir) ||
			slices.ContainsFunc(reported, func(above string) bool { return isBelow(above, dir) }) {
			continue
		}
		record, err := baseline.Load(dir)
		if err == nil {
			err = record.LookAround(nil)
		}
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		level, by := record.LevelAround(linters.MissingBaseline)
		if len(record.Summarized()) > 0 || level == config.Off {
			continue
		}
		ok, err := covers(targets, nil, dir, func(string) bool { return true })
		if err != nil {
			return nil, err
		}
		if ok {
			out, reported = append(out, engine.NewModule(o, dir, by, level).Issue), append(reported, dir)
		}
	}
	return out, nil
}

// unreadRecords returns the findings about the records whose go.mod the change
// removed, but for the one that configFindings has for the module. That knows only
// those with a package to lint, and not one in testdata.
func (b *changedBaseline) unreadRecords(o engine.Options, targets *engine.Targets, repo *changed.Repo, ref changed.Reference, diff *changed.Diff) ([]report.Issue, error) {
	targets = targets.Joining(b.addedModules(repo, ref, diff))
	// A go.mod can also have become a link to nothing.
	names := slices.Concat(diff.Removed(), diff.Changed())
	slices.Sort(names)
	var out []report.Issue
	for _, dir := range b.modulesOf(repo, slices.Compact(names), func(name, dir string) bool {
		return hasDir(dir) && !load.IsModuleRoot(dir) && repo.Has(ref, name)
	}) {
		module := b.lintedAbove(dir)
		if module == "" || nestedIn(module, dir) {
			continue
		}
		around, err := b.recordOf(module)
		if err != nil {
			return nil, err
		}
		if _, by := around.LevelAround(linters.MissingBaseline); by == dir {
			continue // the one that configFindings has for the module
		}
		record, err := baseline.Load(dir)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		level := record.HighestLevelOf(linters.MissingBaseline)
		if level == config.Off {
			continue
		}
		ok, err := covers(targets, nil, dir, func(string) bool { return true })
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		f, err := engine.UnreadRecord(o, module, b.now.ModuleConfigs[module], dir, level)
		if err != nil {
			return nil, err
		}
		out = append(out, f.Issue)
	}
	return out, nil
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
		name, ok := repo.Rel(module)
		if !ok {
			continue
		}
		if rel, err := filepath.Rel(filepath.Join(repo.Root, filepath.FromSlash(name)), dir); err == nil && filepath.IsLocal(rel) {
			return filepath.Join(module, rel)
		}
		if root, ok := strings.CutSuffix(module, string(filepath.Separator)+filepath.FromSlash(name)); ok {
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

// lostRecords returns the directories whose record the change removed.
func lostRecords(repo *changed.Repo, ref changed.Reference) ([]string, error) {
	touched, err := repo.BaselinesTouched(ref)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, dir := range touched {
		record, err := baseline.Load(dir)
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		if len(record.Summarized()) == 0 {
			out = append(out, dir)
		}
	}
	return out, nil
}

// lost adds, to the findings that the change made, those about the records in
// dirs that it removed and that had a higher level of golyze/missing-baseline
// than what covers their files now. Removing a record together with the rules
// would leave nothing that asks for one.
func (b *changedBaseline) lost(o engine.Options, added, existing []moduleFindings, dirs []string, targets *engine.Targets, repo *changed.Repo, tree *changed.Tree, moduleBefore func(string) (string, error)) ([]moduleFindings, error) {
	for _, module := range b.linted() {
		from, err := moduleBefore(module)
		if err != nil {
			return nil, err
		}
		record, err := b.recordOf(module)
		if err != nil {
			return nil, err
		}
		level, by := record.HighestLevelOf(linters.MissingBaseline), ""
		for _, m := range slices.Concat(added, existing) {
			for _, f := range m.found {
				if m.module == module && f.Rule == linters.MissingBaseline && f.Level != "" {
					level = max(level, levelOf(f.Level))
				}
			}
		}
		nearest, err := baseline.NearestLevels(tree.Path(from), tree.Path(repo.Root))
		if err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		for _, dir := range dirs {
			was := nearest
			if dir != from && isBelow(from, dir) {
				rel, _ := filepath.Rel(from, dir)
				if now := filepath.Join(module, rel); !hasDir(now) || nestedIn(module, now) {
					continue // removed, or no concern of this module
				}
				if was, err = baseline.LoadLevels(tree.Path(dir)); err != nil {
					return nil, &engine.ConfigError{Err: err}
				}
			}
			if was == nil || was.Dir() != tree.Path(dir) {
				continue
			}
			if l := was.HighestLevelOf(linters.MissingBaseline); l > level {
				level, by = l, dir
			}
		}
		if by == "" {
			continue
		}
		ok, err := covers(targets, b.now.Files, module, func(file string) bool { return b.moduleOf(file) == module })
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		f, err := engine.LostRecord(o, module, b.now.ModuleConfigs[module], b.spelled(repo, by), level)
		if err != nil {
			return nil, err
		}
		added = append(added, moduleFindings{module: module, found: []engine.ConfigFinding{f}})
	}
	return added, nil
}

func levelOf(name string) config.Level {
	for _, l := range []config.Level{config.Shadow, config.Warning, config.Error} {
		if l.String() == name {
			return l
		}
	}
	return config.Off
}

func hasDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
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

// covers reports whether the targets, if there are any, cover one of the Go
// files below dir that a finding concerns, or name a file there that is never
// linted, such as the golyze.yaml that the change made weaker.
func covers(targets *engine.Targets, linted []string, dir string, concerns func(file string) bool) (bool, error) {
	if len(targets.Patterns()) == 0 || targets.NamesUnlinted(dir) {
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
func (b *changedBaseline) divideConfigs(o engine.Options, now []moduleFindings, repo *changed.Repo, tree *changed.Tree, moduleBefore func(string) (string, error), renamed *renamedRules) (added, existing []moduleFindings, err error) {
	for _, m := range now {
		from, err := moduleBefore(m.module)
		if err != nil {
			return nil, nil, err
		}
		before := (&olderModule{o, repo, tree, b.now.RuleReader(), m.module, tree.Path(from)}).findings(b.now.ModuleConfigs[m.module], m.around)
		for i := range before {
			before[i] = before[i].Renamed(renamed.byModule[m.module])
		}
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
	// rules is what is known of the Go rules now.
	rules *engine.RuleReader
	// now is its directory in the working tree, and dir in tree.
	now, dir string
}

// findings are those about the configurations of the module, which now are at
// paths, with the records around it that are now in the directories around. There
// are none when something cannot be read, or the module is new, so that what
// there is now counts as new.
func (m *olderModule) findings(paths, around []string) []engine.ConfigFinding {
	if !load.IsModuleRoot(m.dir) {
		return nil
	}
	record, err := baseline.Load(m.dir)
	if err != nil {
		return nil
	}
	var places []baseline.Place
	for _, dir := range around {
		if dir = m.path(dir); !nestedIn(m.dir, dir) {
			places = append(places, baseline.Place{Dir: dir, From: m.tree.Outside(dir)})
		}
	}
	if err := record.TakeAround(places); err != nil {
		return nil
	}
	then := engine.Options{Dir: m.dir, Configs: config.NearestIn(m.tree.Outside, upgradedConfig, engine.Presets)}
	var were []string
	for _, path := range paths {
		if path = m.path(path); then.Configs.Exists(path) && !nestedIn(m.dir, filepath.Dir(path)) {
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
	found, err := engine.ConfigFindings(then, m.dir, were, record, m.rules.At(m.path))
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

func issuesOf(modules []moduleFindings) []report.Issue {
	var out []report.Issue
	for _, m := range modules {
		for _, f := range m.found {
			out = append(out, f.Issue)
		}
	}
	return engine.DistinctIssues(out)
}

// withoutRecord reports whether the change made one of the findings that a
// module has no record, which then stands for those about its suppressions too.
func withoutRecord(added []moduleFindings, module, level string) bool {
	return slices.ContainsFunc(added, func(m moduleFindings) bool {
		return m.module == module && slices.ContainsFunc(m.found, func(f engine.ConfigFinding) bool {
			return f.Unrecorded && config.AtLeast(f.Level, level)
		})
	})
}
