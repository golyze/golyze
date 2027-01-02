package cli

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

// unrecordedLine has the old findings of a module that golyze run reports only since the
// change, all for one reason.
type unrecordedLine struct {
	report.Unrecorded
	module string
	found  []report.Issue
	// lost: the baseline had them before the change. The others are of rules that the
	// change turned on or made stricter.
	lost    bool
	command escape.Command // the one in Text, if there is one
}

// nowUnrecorded finds the old findings that golyze run reports only since the change, but
// for those that a raised `go` line shows or that came into the build.
type nowUnrecorded struct {
	c       *comparison
	records *changedBaseline
	weaker  *weakerChange
	covered map[report.Issue]bool
	// was is the code before the change as it was built, judged by the configuration of
	// now, and tree lints it.
	was  *findings
	tree treeRun
	// match is changed.Match for that code.
	match func(now, before []report.Issue) (added, existing []report.Issue, err error)
}

// find returns them by module, given what the change did not add. It compares with what
// golyze run reported before the change: by the configuration and the record of then.
func (u *nowUnrecorded) find(existing []report.Issue) ([]*unrecordedLine, error) {
	pending := u.pending(existing)
	if len(pending) == 0 {
		return nil, nil
	}
	recorded, modules, err := u.recordsBefore()
	if err != nil {
		return nil, err
	}
	stricter, err := u.canBeStricter(pending)
	if err != nil || !stricter && len(recorded) == 0 {
		return nil, err
	}
	was := u.was
	if stricter {
		if was, err = u.asConfigured(modules); err != nil {
			return nil, err
		}
	}
	shown, hidden := reportedWith(was, recorded)
	fork, err := u.c.repo.Fork(u.c.reference)
	if err != nil {
		return nil, err
	}
	if fork != nil {
		// Of the entries that the reference has got since, the branch lost none.
		hidden = slices.DeleteFunc(hidden, func(is report.Issue) bool {
			if is.Suppressed {
				return false // shown has it
			}
			module, e, _ := was.entryOf(is)
			had := u.c.edits.RecordIn(fork.Commit, modules[module])[e] > 0
			if !had {
				shown = append(shown, is)
			}
			return !had
		})
	}
	since, err := u.notIn(existing, shown)
	if err != nil {
		return nil, err
	}
	_, covered, err := u.match(existing, hidden)
	if err != nil {
		return nil, err
	}
	lost := map[report.Issue]bool{}
	for _, is := range covered {
		lost[is] = true
	}
	pending = slices.DeleteFunc(pending, func(is report.Issue) bool { return !since[is] || slices.Contains(was.Failed, is.Rule) })
	if fork != nil {
		level, done, err := u.levelsAt(fork.Reference)
		if err != nil {
			return nil, err
		}
		defer done()
		pending = slices.DeleteFunc(pending, func(is report.Issue) bool { return !lost[is] && level(is) >= levelOf(is) })
	}
	return u.lines(pending, lost), nil
}

// pending returns the old findings that golyze run reports, without those of the entries
// that another line is about.
func (u *nowUnrecorded) pending(existing []report.Issue) []report.Issue {
	type entry struct {
		module string
		baseline.Entry
	}
	told := map[entry]bool{}
	tell := func(found []report.Issue) {
		for _, is := range found {
			module, e, _ := u.c.now.EntryOf(is)
			told[entry{module, e}] = true
		}
	}
	for _, l := range u.c.raisedGo {
		tell(l.found)
	}
	for _, l := range u.c.intoBuild {
		tell(l.found)
	}
	// With one finding too many, golyze run reports all of an entry.
	above := (&engine.Result{Kept: engine.Kept{Issues: existing, ModuleDirs: u.c.now.ModuleDirs}}).Entries()
	for module, record := range u.records.records {
		above[module] = record.Above(above[module])
	}
	var out []report.Issue
	for _, is := range report.Distinct(existing) {
		if module, e, ok := u.c.now.EntryOf(is); ok && u.covered[is] && above[module][e] > 0 && !told[entry{module, e}] && !slices.Contains(u.was.Failed, is.Rule) {
			out = append(out, is)
		}
	}
	return out
}

// recordsBefore returns the records of the modules that had one, by the directory in the
// tree, and where each of these modules is now. Before a directory got a go.mod of its own,
// its code was in the record of a module that the run of now does not lint.
func (u *nowUnrecorded) recordsBefore() (recorded map[string]baseline.Counts, modules map[string]string, err error) {
	recorded, modules = map[string]baseline.Counts{}, map[string]string{}
	for _, module := range u.c.now.ModuleDirs {
		from, err := u.weaker.moduleBefore(module)
		if err != nil {
			return nil, nil, err
		}
		dir := u.tree.tree.PathForGo(from)
		modules[dir] = module
		// Without asking git, for a repository that has none.
		if !config.Exists(baseline.Path(dir)) {
			continue
		}
		if had := u.c.edits.RecordBefore(module); len(had) > 0 {
			recorded[dir] = had
		}
	}
	for _, dir := range u.was.ModuleDirs {
		if _, known := modules[dir]; known || !config.Exists(baseline.Path(dir)) {
			continue
		}
		module := u.tree.tree.Original(dir)
		modules[dir] = module
		if had := u.c.edits.RecordIn(u.c.reference.Commit, module); len(had) > 0 {
			recorded[dir] = had
		}
	}
	return recorded, modules, nil
}

// canBeStricter reports whether the change touched what decides how the rules of the
// findings judge code, or moved a file of one to where other rules can apply. Of the go.mod
// of a module, that is only a premise.
func (u *nowUnrecorded) canBeStricter(pending []report.Issue) (bool, error) {
	if slices.ContainsFunc(pending, func(is report.Issue) bool { return !config.Exists(u.tree.tree.Path(is.Written().Filename)) }) {
		return true, nil
	}
	if u.weaker.then == nil {
		return false, nil
	}
	more, err := u.weaker.depends()
	if err != nil {
		return false, err
	}
	touched, err := u.c.repo.TouchedConfigs(u.c.reference, more)
	if err != nil {
		return false, err
	}
	var goMods []string
	for _, module := range u.c.now.ModuleDirs {
		if name, ok := u.c.repo.Rel(filepath.Join(module, "go.mod")); ok {
			goMods = append(goMods, name)
		}
	}
	if slices.ContainsFunc(touched, func(name string) bool { return !slices.Contains(goMods, name) }) {
		return true, nil
	}
	for _, is := range pending {
		c, err := u.weaker.o.Configs.In(filepath.Dir(is.Written().Filename))
		if err != nil {
			return false, err
		}
		if c.Rules[is.Rule].Premise != nil {
			return true, nil
		}
	}
	return false, nil
}

// asConfigured lints the code before the change with the configuration that it had. modules
// is that of recordsBefore.
func (u *nowUnrecorded) asConfigured(modules map[string]string) (*findings, error) {
	run := u.tree
	run.warn = func(string) {} // the run with the configuration of now has said it
	if run.o.Config != nil {
		given := run.o.Config.Path
		if !filepath.IsAbs(given) {
			given = filepath.Join(run.o.Dir, given)
		}
		if _, inRepo := u.c.repo.Rel(given); inRepo {
			if given = run.tree.Path(given); !config.Exists(given) {
				return &findings{}, nil // the change made it
			}
		}
		run.config = given
	}
	found, err := run.lint(func(*exec.Cmd) {}, treeInput{Own: u.c.repo.Root})
	if _, ok := errors.AsType[*engine.ConfigError](err); ok {
		return &findings{}, nil // golyze run reported nothing then either
	}
	if err != nil {
		return nil, err
	}
	out := *found
	out.Issues = slices.DeleteFunc(slices.Clone(found.Issues), func(is report.Issue) bool { return run.tree.TypesOnly(is.Pos.Filename) })
	for i, is := range out.Issues {
		if module, e, ok := found.entryOf(is); ok {
			out.Issues[i].Rule = u.weaker.renamed.byModule[modules[module]].For(e.Dir, is.Rule)
		}
	}
	// Findings can be missing there.
	return out.withOldFor(u.was, out.Untyped).withOldAsWellFor(u.was, out.ImportsUntyped), nil
}

// entryOf is that of the engine's Result.
func (f *findings) entryOf(is report.Issue) (string, baseline.Entry, bool) {
	return (&engine.Result{Kept: engine.Kept{ModuleDirs: f.ModuleDirs}}).EntryOf(is)
}

// reportedWith divides findings into those that golyze run reports with the records, by the
// directory of the module, and those that it does not show. Both have the suppressed ones,
// which changed.Match needs.
func reportedWith(found *findings, recorded map[string]baseline.Counts) (shown, hidden []report.Issue) {
	all := (&engine.Result{Kept: engine.Kept{Issues: found.Issues, ModuleDirs: found.ModuleDirs}}).Entries()
	for _, is := range found.Issues {
		module, e, ok := found.entryOf(is)
		switch {
		case !ok:
		case is.Suppressed:
			shown, hidden = append(shown, is), append(hidden, is)
		case all[module][e] <= recorded[module][e]:
			hidden = append(hidden, is)
		default:
			shown = append(shown, is)
		}
	}
	return shown, hidden
}

// notIn returns those of the old findings that were not reported before, as errors where
// they are errors now: what only warned let golyze run pass.
func (u *nowUnrecorded) notIn(existing, shown []report.Issue) (map[report.Issue]bool, error) {
	out := map[report.Issue]bool{}
	for _, level := range []config.Level{config.Error, config.Warning} {
		now := slices.DeleteFunc(slices.Clone(existing), func(is report.Issue) bool { return levelOf(is) != level })
		before := slices.DeleteFunc(slices.Clone(shown), func(is report.Issue) bool { return levelOf(is) < level && !is.Suppressed })
		since, _, err := u.match(now, before)
		if err != nil {
			return nil, err
		}
		for _, is := range since {
			out[is] = true
		}
	}
	return out, nil
}

func levelOf(is report.Issue) config.Level {
	for _, level := range []config.Level{config.Error, config.Warning, config.Shadow} {
		if is.Level == level.String() {
			return level
		}
	}
	return config.Off
}

// levelsAt returns the function that tells at which level the rule of a finding was in its
// file at a reference.
func (u *nowUnrecorded) levelsAt(ref changed.Reference) (level func(report.Issue) config.Level, done func(), err error) {
	more, err := u.weaker.depends()
	if err != nil {
		return nil, nil, err
	}
	then, err := u.c.repo.ConfigsAt(ref, more)
	if err != nil {
		return nil, nil, err
	}
	if then == nil {
		return levelOf, func() {}, nil
	}
	at := &weakerChange{o: u.weaker.o, repo: u.c.repo, then: then, was: config.NearestIn(then.At, engine.Presets)}
	return func(is report.Issue) config.Level {
		file := is.Written().Filename
		if name, ok := u.c.repo.Rel(file); ok {
			if old := u.c.diff.Old(name); old != "" {
				file = filepath.Join(u.c.repo.Root, filepath.FromSlash(old))
			}
		}
		file = then.Path(file)
		name := ""
		if at.o.Config == nil {
			name = at.was.Path(filepath.Dir(file))
		} else if name = at.givenBefore(); name == "" {
			return config.Off
		}
		c, err := at.was.File(name)
		if err != nil || c.Ignored(file) {
			return config.Off
		}
		return c.LevelIn(is.Rule, c.Matching(file))
	}, then.Close, nil
}

// lines divides the findings by module and reason.
func (u *nowUnrecorded) lines(found []report.Issue, lost map[report.Issue]bool) (out []*unrecordedLine) {
	for _, module := range slices.Sorted(slices.Values(u.c.now.ModuleDirs)) {
		for _, reason := range []bool{false, true} {
			l := &unrecordedLine{module: module, lost: reason}
			for _, is := range found {
				if in, _, _ := u.c.now.EntryOf(is); in == module && lost[is] == reason {
					l.found = append(l.found, is)
				}
			}
			if len(l.found) > 0 {
				out = append(out, l)
			}
		}
	}
	return out
}

func (c *comparison) describeUnrecorded(updates *updateCommands) {
	for _, l := range c.unrecorded {
		l.Rules, l.Text, l.command = inOldCode(c.now, l.found, updates.in(l.module))
		if l.lost {
			l.Text = "the baseline no longer covers " + l.Text
		} else {
			l.Text = "this change makes golyze check more, which shows " + l.Text
		}
	}
}

func writeUnrecorded(w io.Writer, unrecorded []*unrecordedLine) {
	for _, l := range unrecorded {
		fmt.Fprintln(w, escape.Text(l.Text))
	}
}

// ownConfigs finds the configurations that the files of a tree have there. root is that of
// the repository, outside of which they are only in their own place.
func ownConfigs(tree, root, given string) (*config.Lookup, error) {
	at := func(file string) string {
		rel, ok := pathname.Below(tree, file)
		if !ok || pathname.Within(filepath.Join(tree, root), file) {
			return file
		}
		return filepath.Join(string(filepath.Separator), rel)
	}
	lookup := config.NearestIn(at, engine.Presets)
	if given == "" {
		return lookup, nil
	}
	c, err := lookup.File(given)
	if err != nil {
		return nil, err
	}
	return config.Every(c), nil
}
