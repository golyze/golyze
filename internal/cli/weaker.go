package cli

import (
	"cmp"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/detects"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lettercase"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// weakerChange finds what a change did to make golyze check less, from the
// configurations as they were and as they are.
type weakerChange struct {
	o       engine.Options // of the working tree
	repo    *changed.Repo
	ref     changed.Reference
	diff    *changed.Diff
	b       *changedBaseline
	renamed *renamedRules
	// moduleBefore returns where a module was.
	moduleBefore func(module string) (string, error)

	then *changed.Configs
	was  *config.Lookup
	out  []report.Weaker
	// globs become lines of out after every configuration is compared.
	globs []engine.WeakerGlob
	// lowered has the versions before the change of what it lowered, by go.mod.
	lowered map[string]map[string]string
	// modBefore has whether git had a go.mod in a directory at ref.
	modBefore map[string]bool
	// packages are those that the change moved.
	packages []movedPackage
}

// find returns the list, and an error when what was there before cannot be read.
func (w *weakerChange) find() (out []report.Weaker, err error) {
	more, err := w.depends()
	if err != nil {
		return nil, err
	}
	if w.packages, err = w.movedPackages(); err != nil {
		return nil, err
	}
	if w.then, err = w.repo.ConfigsAt(w.ref, more); err != nil {
		return nil, err
	}
	if w.then == nil {
		if err := w.movedCode(); err != nil {
			return nil, err
		}
		return w.lines(), nil
	}
	defer func() {
		if err != nil {
			out, err = nil, errors.New(w.then.Original(err.Error()))
		}
	}()
	w.was = config.NearestIn(w.then.At, engine.Presets)
	added := w.b.addedModules(w.repo, w.ref, w.diff)
	for _, module := range w.b.linted() {
		from, err := w.moduleBefore(module)
		if err != nil {
			return nil, err
		}
		if was := w.then.Path(from); load.IsModuleRoot(was) {
			if err := w.module(module, was); err != nil {
				return nil, err
			}
		}
	}
	if err := w.newModules(added); err != nil {
		return nil, err
	}
	w.out = append(w.out, engine.WeakerGlobs(w.globs)...)
	if err := w.movedCode(); err != nil {
		return nil, err
	}
	return w.lines(), nil
}

// close removes the copy of the configurations, which tagsBefore reads after find.
func (w *weakerChange) close() {
	if w.then != nil {
		w.then.Close()
	}
}

// tagsBefore returns the build tags that the configuration of the files in a directory set
// at the reference, given by the name that it had there. It reports false when they are
// those of now, and when golyze cannot tell.
func (w *weakerChange) tagsBefore(dir string, now []string) ([]string, bool) {
	if w.was == nil {
		return nil, false
	}
	path := ""
	if w.o.Config == nil {
		path = w.was.Path(w.then.Path(dir))
	} else if path = w.givenBefore(); path == "" {
		return nil, false
	}
	c, err := w.was.File(path)
	if err != nil || engine.SameTags(c.BuildTags(), now) {
		return nil, false
	}
	return c.BuildTags(), true
}

// givenBefore returns where the copy has the file of --config, or "" without one.
func (w *weakerChange) givenBefore() string {
	path := w.o.Config.Path
	if !filepath.IsAbs(path) {
		path = filepath.Join(w.o.Dir, path)
	}
	if before := w.then.Path(path); before != path && config.Exists(before) {
		return before
	}
	return ""
}

// lines returns out in order, each once.
func (w *weakerChange) lines() (out []report.Weaker) {
	slices.SortStableFunc(w.out, func(a, b report.Weaker) int {
		return cmp.Or(cmp.Compare(a.Pos.Filename, b.Pos.Filename), a.Pos.Line-b.Pos.Line)
	})
	for _, is := range w.out {
		is.Text = escape.Text(is.Text)
		if !slices.Contains(out, is) { // several configurations can extend a file
			out = append(out, is)
		}
	}
	return out
}

// depends lists what the configurations of the run depend on beside the files that
// have a name that golyze knows: what they extend, and all that their rules are
// read from.
func (w *weakerChange) depends() (out changed.Depends, err error) {
	abs := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(w.o.Dir, path)
		}
		return path
	}
	var rules []string
	for _, module := range w.b.linted() {
		for _, path := range w.b.now.ModuleConfigs[module] {
			c, err := w.o.Configs.File(path)
			if err != nil {
				return out, err
			}
			for _, file := range c.Files {
				out.Trees = append(out.Trees, abs(file))
			}
			for _, dir := range c.RuleDirs {
				rules = append(rules, abs(dir))
			}
		}
	}
	slices.Sort(rules)
	for _, dir := range engine.GoModules(slices.Compact(rules)) {
		out.Trees = append(out.Trees, dir)
		replacedDirs(dir, &out)
		read := detects.ReadGoModule(dir)
		for _, f := range read.Files {
			out.Files = append(out.Files, f.Path)
		}
		for _, d := range read.Dirs {
			out.Dirs = append(out.Dirs, d.Path)
		}
		for _, e := range read.Embeds {
			out.Embeds = append(out.Embeds, changed.Embed(e))
		}
	}
	return out, nil
}

// replacedDirs adds the directories that the go.mod of Go rules takes modules from.
// Of those around the rules, only what the rules are read from counts, and the
// links to them.
func replacedDirs(rules string, out *changed.Depends) {
	data, err := os.ReadFile(filepath.Join(rules, "go.mod"))
	if err != nil {
		return
	}
	for _, dir := range changed.Replaced(data) {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(rules, dir)
		}
		if pathname.Within(dir, rules) {
			out.Links = append(out.Links, dir)
		} else {
			out.Trees = append(out.Trees, dir)
		}
	}
}

func (w *weakerChange) add(file, text string) {
	w.out = append(w.out, report.Weaker{Pos: report.Position{Filename: file, Line: 1, Column: 1}, Text: text})
}

// module compares the configurations of a module, which was in the directory was of
// the copy.
func (w *weakerChange) module(module, was string) error {
	ignored, err := engine.WeakerGoMod(w.o, was, module)
	if err != nil {
		return err
	}
	w.out = append(w.out, ignored...)
	if err := w.goMod(module, was); err != nil {
		return err
	}
	if w.o.Config != nil {
		if before := w.givenBefore(); before != "" {
			return w.compare(module, was, before, w.o.Config.Path)
		}
		return nil
	}
	places, err := w.repo.PlacesNow(w.ref, w.diff, nil)
	if err != nil {
		return err
	}
	paired := map[string]bool{} // by onDisk
	for _, before := range w.configsIn(was) {
		now := w.now(module, was, before)
		if !config.Exists(now) {
			if to := places.Packages[w.original(filepath.Dir(before))]; to != "" && config.Exists(filepath.Join(to, config.FileName)) {
				now = filepath.Join(w.b.spelled(w.repo, to), config.FileName)
			}
		}
		if !config.Exists(now) {
			if hasGoFilesBelow(module, filepath.Dir(now)) {
				w.add(now, "this configuration is gone")
				continue
			}
			// git can take the files of a package for renamed, and with them
			// the directory is gone from here though the code is still checked.
			moved, bare, err := w.movedFrom(module, before)
			if err != nil {
				return err
			}
			if bare {
				w.add(now, "this configuration is gone")
			}
			for _, to := range moved {
				paired[onDisk(to)] = true
				if err := w.compare(module, was, before, to); err != nil {
					return err
				}
			}
			continue
		}
		paired[onDisk(now)] = true
		if pathname.Within(module, now) && nestedIn(module, filepath.Dir(now)) {
			continue // its files are those of the new module
		}
		if err := w.compare(module, was, before, now); err != nil {
			return err
		}
	}
	for _, now := range w.b.now.ModuleConfigs[module] {
		if paired[onDisk(now)] {
			continue
		}
		dir := filepath.Dir(now)
		in := was
		if rel, ok := pathname.Below(module, dir); ok {
			in = filepath.Join(was, rel)
		}
		above := w.was.Path(in)
		if above == "" || load.IgnoredByGoMod(was, in) {
			continue // nothing was configured, or nothing was checked
		}
		// What the change did to the one above has lines of its own.
		if at := w.now(module, was, above); paired[onDisk(at)] {
			if ok, err := w.keepsAll(now, at); err != nil {
				return err
			} else if ok {
				continue
			}
		}
		name := "this module"
		if rel, err := filepath.Rel(module, dir); err == nil && rel != "." {
			name = filepath.ToSlash(rel)
		}
		w.add(now, name+" has a configuration of its own: "+engine.ConfigName(engine.Options{Dir: was}, was, above)+" does not apply there")
	}
	return nil
}

// keepsAll reports whether a new configuration is sure to make golyze check no less. It
// has to extend the one above, so that what is added there later applies here too, and
// to be no weaker than that one is now or than what applied to the code that the change
// moved here.
func (w *weakerChange) keepsAll(now, above string) (bool, error) {
	c, err := w.o.Configs.File(now)
	if err != nil {
		return false, err
	}
	if !slices.ContainsFunc(c.Files, func(file string) bool { return onDisk(file) == onDisk(above) }) {
		return false, nil
	}
	over, err := w.o.Configs.File(above)
	if err != nil {
		return false, err
	}
	rules := w.b.now.RuleReader()
	added := engine.Applied{Config: c, Rules: rules}
	if !added.NoWeaker(engine.Applied{Config: over, Rules: rules}) {
		return false, nil
	}
	for before, files := range w.movedUnder(now) {
		c, err := w.was.File(before)
		if err != nil {
			return false, err
		}
		if !added.NoWeakerFor(files, engine.Applied{Config: c, Rules: rules.At(w.then.Path)}) {
			return false, nil
		}
	}
	return true, nil
}

// movedUnder returns the Go files that the change moved to where a configuration applies,
// by the configuration that they had.
func (w *weakerChange) movedUnder(now string) map[string][]engine.MovedFile {
	moved := map[string]string{}
	for _, name := range w.diff.Changed() {
		if old := w.diff.Old(name); old != "" && old != name && path.Ext(name) == ".go" {
			moved[name] = old
		}
	}
	for _, p := range w.packages {
		maps.Copy(moved, p.files)
	}
	out := map[string][]engine.MovedFile{}
	for name, old := range moved {
		dir := w.dirNow(path.Dir(name))
		if onDisk(w.o.Configs.Path(dir)) != onDisk(now) || !w.checkedBefore(path.Dir(old)) {
			continue
		}
		f := engine.MovedFile{
			Name: filepath.Join(dir, path.Base(name)),
			Was:  w.then.Path(filepath.Join(w.repo.Root, filepath.FromSlash(old))),
		}
		if !engine.GeneratedFile(f.Name) { // checked in neither place
			before := w.was.Path(filepath.Dir(f.Was))
			out[before] = append(out[before], f)
		}
	}
	return out
}

// movedFrom looks at the Go files of a module that a configuration applied to and
// that the change renamed. It returns the configurations below the module that
// apply to them now, and bare when one of them has none.
func (w *weakerChange) movedFrom(module, before string) (to []string, bare bool, err error) {
	wasIn, ok, err := w.nameBefore(module)
	if !ok || err != nil {
		return nil, false, err
	}
	for _, name := range w.diff.Changed() {
		old := w.diff.Old(name)
		if old == "" || old == name || path.Ext(name) != ".go" || !w.inModuleBefore(wasIn, old) ||
			w.was.Path(w.then.Path(filepath.Join(w.repo.Root, filepath.FromSlash(path.Dir(old))))) != before {
			continue
		}
		dir := w.b.spelled(w.repo, filepath.Join(w.repo.Root, filepath.FromSlash(path.Dir(name))))
		if !checks(module, dir) || nestedIn(module, dir) {
			continue
		}
		found := ""
		for ; found == "" && dir != module; dir = filepath.Dir(dir) {
			if file := filepath.Join(dir, config.FileName); config.Exists(file) {
				found = file
			}
		}
		switch {
		case found == "":
			bare = true
		case !slices.Contains(to, found):
			to = append(to, found)
		}
	}
	return to, bare, nil
}

// nameBefore returns the name in the repository that the directory of a module
// had at the reference.
func (w *weakerChange) nameBefore(module string) (string, bool, error) {
	from, err := w.moduleBefore(module)
	if err != nil {
		return "", false, err
	}
	name, ok := w.repo.Rel(from)
	return name, ok, nil
}

// inModuleBefore reports whether a file at the reference, named as in the
// repository, was in the module in the directory module, not in one below it.
func (w *weakerChange) inModuleBefore(module, name string) bool {
	dir := path.Dir(name)
	for ; dir != module; dir = path.Dir(dir) {
		if dir == "." || dir == "/" {
			return false
		}
		has, ok := w.modBefore[dir]
		if !ok {
			has = w.repo.Has(w.ref, path.Join(dir, "go.mod"))
			w.modBefore[dir] = has
		}
		if has {
			return false
		}
	}
	return true
}

// checks reports whether a run in a module looks into a directory below it, other
// modules aside.
func checks(module, dir string) bool {
	rel, ok := pathname.Below(module, dir)
	return ok && !load.IgnoredByGoMod(module, dir) &&
		(rel == "." || !slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), load.SkippedDir))
}

// goMod compares the versions in the go.mod of a module.
func (w *weakerChange) goMod(module, was string) error {
	configs := []*config.Config{w.o.Config}
	if w.o.Config == nil {
		c, err := w.o.Configs.In(module)
		if err != nil {
			return err
		}
		configs[0] = c
		for _, path := range w.b.now.ModuleConfigs[module] {
			if c, err = w.o.Configs.File(path); err != nil {
				return err
			}
			configs = append(configs, c)
		}
	}
	lower := engine.LoweredGoMod(was, module, configs)
	w.lowered[filepath.Join(module, "go.mod")] = lower.From
	w.out = append(w.out, lower.Weaker...)
	return nil
}

// configsIn lists the configurations that files of a module in the copy had.
func (w *weakerChange) configsIn(module string) []string {
	var out []string
	if path := w.was.GoModPath(module); path != "" {
		out = append(out, path)
	}
	_ = load.WalkListed(module, module, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == config.FileName && !slices.Contains(out, path) {
			out = append(out, path)
		}
		return nil
	})
	return out
}

// onDisk returns the one name of a file that there are several names for, such as
// that of the reference where a rename changed only the letter case.
func onDisk(file string) string { return lettercase.OnDisk(pathname.RealParent(file)) }

// original returns the name in the repository of a directory of the copy.
func (w *weakerChange) original(dir string) string {
	rel, err := filepath.Rel(w.then.Dir, dir)
	if err != nil {
		return dir
	}
	return filepath.Join(w.repo.Root, rel)
}

// now returns the name that a file of the copy has now, if it is still there. The
// module can have moved, and what is in it with it.
func (w *weakerChange) now(module, was, file string) string {
	if rel, ok := pathname.Below(was, file); ok {
		return filepath.Join(module, rel)
	}
	if !pathname.Within(w.then.Dir, file) {
		if at := w.then.At(file); at != file {
			return at // above the repository
		}
		return file
	}
	there := filepath.Join(w.b.spelled(w.repo, w.original(filepath.Dir(file))), filepath.Base(file))
	if rel, err := filepath.Rel(was, file); err == nil && !config.Exists(there) {
		if moved := filepath.Join(module, rel); config.Exists(moved) {
			return moved // a workspace moved, with what is above its modules
		}
	}
	return there
}

func (w *weakerChange) compare(module, was, before, now string) error {
	then, err := w.was.File(before)
	if err != nil {
		return err
	}
	c, err := w.o.Configs.File(now)
	if err != nil {
		return err
	}
	pair := engine.ConfigPair{
		Was: then, Now: c, At: w.then.At,
		Path:   func(file string) string { return w.now(module, was, file) },
		OldIDs: w.renamed.byModule[module].IDsOf(engine.ConfigName(w.o, module, now)),
		SameGoRules: func(dir string) bool {
			return slices.ContainsFunc(w.renamed.rules, func(r changed.RenamedRule) bool { return pathname.Same(r.Dir, dir) })
		},
	}
	rules := w.b.now.RuleReader()
	found, globs, err := engine.WeakerConfig(w.o, pair, rules.At(w.then.Path), rules)
	w.out = append(w.out, found...)
	w.globs = append(w.globs, globs...)
	return err
}

// newModules lists the modules that the change took out of those of the run.
func (w *weakerChange) newModules(added []string) error {
	var told []string
	for _, dir := range added {
		module := w.b.lintedAbove(dir)
		// Files that were in another module before did not leave this one.
		if module == "" || module == dir || nestedIn(module, filepath.Dir(dir), added...) ||
			slices.ContainsFunc(told, func(above string) bool { return pathname.Within(above, dir) }) {
			continue
		}
		rel, err := filepath.Rel(module, dir)
		if err != nil || !checks(module, dir) {
			continue // no run looked there
		}
		// git can take a new go.mod for the one of a module that is gone, so
		// the code tells whether the module only moved.
		if name, ok := w.repo.Rel(filepath.Join(dir, "go.mod")); ok && w.diff.Old(name) != name && w.diff.Old(name) != "" {
			took, err := w.tookFrom(module, dir)
			if err != nil {
				return err
			}
			if !took {
				continue
			}
		}
		told = append(told, dir)
		w.add(filepath.Join(dir, "go.mod"), filepath.ToSlash(rel)+" is a module of its own: a run in this module does not check it")
	}
	return nil
}

// tookFrom reports whether a new module in dir has Go files that were in module
// before, or replaces some that the change deleted.
func (w *weakerChange) tookFrom(module, dir string) (bool, error) {
	wasIn, ok, err := w.nameBefore(module)
	if !ok || err != nil {
		return false, err
	}
	took := false
	err = load.WalkListed(dir, dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(file) != ".go" {
			return nil
		}
		name, ok := w.repo.Rel(file)
		if !ok {
			return nil
		}
		// A file that git ignores was not there at the reference.
		if old := w.diff.Old(name); old != "" && w.inModuleBefore(wasIn, old) && (old != name || w.repo.Has(w.ref, old)) {
			took = true
			return filepath.SkipAll
		}
		return nil
	})
	if took || err != nil {
		return took, err
	}
	rel, err := filepath.Rel(module, dir)
	if err != nil {
		return false, err
	}
	below := path.Join(wasIn, filepath.ToSlash(rel)) + "/"
	return slices.ContainsFunc(w.diff.Removed(), func(old string) bool {
		if path.Ext(old) != ".go" || !strings.HasPrefix(old, below) || !w.inModuleBefore(wasIn, old) || w.diff.Now(old) != old {
			return false
		}
		_, err := os.Lstat(filepath.Join(w.repo.Root, filepath.FromSlash(old)))
		return errors.Is(err, fs.ErrNotExist)
	}), nil
}

// hasGoFilesBelow reports whether a Go file is in or below dir, which can be above
// the module, outside what a pattern leaves out of module by name or in its go.mod.
// Unlike load.WalkListed, it looks into other modules.
func hasGoFilesBelow(module, dir string) bool {
	ignored := load.Ignores(module)
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case d.IsDir() && (pathname.Within(module, path) && ignored(path) || path != dir && load.SkippedDir(d.Name())):
			return filepath.SkipDir
		case !d.IsDir() && filepath.Ext(path) == ".go":
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
