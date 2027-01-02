package cli

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/report"
)

var baselineUpdateCommand = command{
	takesPaths: true,
	scoped:     true,
	name:       "baseline update",
	usage:      "golyze baseline update [--base=REV] [--rules <rules>] [--config FILE] [--drop-off-rules] [paths, such as internal/... or, in a workspace, ./api/... ./server/...]",
	about:      "Make the record of existing violations match the code",
	maxArgs:    anyArgs,
	setup:      setupBaselineUpdate,
}

// setupBaselineUpdate is `golyze baseline update`: it records the violations that the
// change did not write, lowers the numbers of what the change touched, and refuses
// the violations in new code.
func setupBaselineUpdate(fs *flag.FlagSet) runFunc {
	cfgPath := fs.String("config", "", "use this configuration for every file, as golyze run does")
	since := newFlag{set: true, base: true}
	fs.Func("base", "compare with this `revision` instead of the merge base with the remote's default branch", func(s string) error {
		if since.rev = s; s == "" {
			return errors.New("it needs a revision")
		}
		return nil
	})
	var only []string
	rulesFlag(fs, &only, "update only the numbers of these `rules`, separated by commas")
	dropOff := fs.Bool("drop-off-rules", false, "also drop the records of files where their rule is off")
	return func(inv invocation) int {
		fail := func(err error) int {
			printError(inv.stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			return fail(err)
		}
		// Without targets, all of the module wherever golyze runs in it.
		start := dir
		if len(inv.args) == 0 {
			if start, err = baseline.ModuleRoot(dir); err != nil {
				return fail(err)
			}
		} else if _, err := baseline.ModuleRoot(dir); err != nil && len(workspaceModules(dir)) == 0 {
			return fail(inModulesOf(err, dir, []string{"baseline", "update"}, inv.flags, inv.args))
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			return fail(err)
		}
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(start, inv.args), "baseline update", inv.line, inv.stderr); failed {
			return code
		}
		u := &recordUpdate{lookup: lookup, config: *cfgPath, stderr: inv.stderr, dropOff: *dropOff, based: since.rev != "", only: only}
		o := engine.Options{Dir: start, Patterns: packagesOf(start, inv.args), Named: inv.args, Config: lookup.Every(), Configs: lookup, Warn: inv.stderr, CacheDir: cache.DefaultDir(), Fresh: true, Progress: true, Golyzes: &golyzes{stderr: inv.stderr}}
		if u.targets, err = engine.ResolveTargets(o); err != nil {
			return fail(err)
		}
		written := o
		written.Patterns = inv.args
		if u.named, err = engine.ResolveTargets(written); err != nil {
			return fail(err)
		}
		// Read before the code is linted, so that a file that changes in the
		// meantime is noticed.
		named := targetModules(start, u.targets)
		records := map[string]*baseline.Record{}
		for _, module := range named {
			if records[module], err = loadToUpdate(dir, module, len(inv.args) == 0 && only == nil); err != nil {
				return fail(err)
			}
		}
		since.load = func(module string) (*baseline.Record, error) {
			for _, dir := range named {
				if pathname.Same(dir, module) {
					return records[dir], nil
				}
			}
			return baseline.Load(module)
		}
		if err := u.lint(o, since, named); err != nil {
			return fail(inBuildOfTargets(err, o, []string{"baseline", "update"}, inv.flags, inv.args))
		}
		writeMisnamed(inv.stderr, lookup, packageDirs(u.now), relativeTo(dir))
		if err := u.writeUnmatched(relativeTo(dir)); err != nil {
			return fail(err)
		}
		if len(u.now.Errors) > 0 {
			for _, e := range u.now.Errors {
				printError(inv.stderr, e)
			}
			fmt.Fprintln(inv.stderr, "golyze: the record is as it was, because findings can be missing")
			return 2
		}
		if err := u.findModules(dir, records, modulesOfRun(start, inv.args, u.now), len(inv.args) == 0); err != nil {
			return fail(err)
		}
		if err := u.checkRules(dir); err != nil {
			return fail(err)
		}
		if err := u.allowed(relativeTo(dir)); err != nil {
			return fail(err)
		}
		outside, err := u.outside(o)
		if err != nil {
			return fail(err)
		}
		var updates []*baseline.Update
		for _, m := range u.modules {
			update, err := m.record.With(m.want)
			if err != nil {
				return fail(err)
			}
			updates = append(updates, update)
		}
		others, err := otherBuilds(u.now, moduleDirs(u.modules), u.targets, u.has)
		if err != nil {
			return fail(err)
		}
		ignored, err := u.newlyIgnored()
		if err != nil {
			return fail(err)
		}
		defer holdSignals()()
		if err := baseline.Write(updates...); err != nil {
			return fail(err)
		}
		return u.write(inv.stdout, dir, updateResult{updates, outside, ignored, others})
	}
}

func moduleDirs(modules []*moduleUpdate) []string {
	var out []string
	for _, m := range modules {
		out = append(out, m.dir)
	}
	return out
}

// loadToUpdate reads the record of a module, also one with files in the conflict of a
// merge when all of the module is updated: with targets or --rules, the numbers that
// the change lowered elsewhere would be lost. dir is where golyze runs.
func loadToUpdate(dir, module string, whole bool) (*baseline.Record, error) {
	var unmerged []string
	if repo, err := changed.OpenForBase(module); err == nil { // or there is no git
		if err := recordCheckedOut(repo, dir, module); err != nil {
			return nil, err
		}
		if unmerged, err = repo.Unmerged(baseline.Path(module)); err != nil {
			return nil, err
		}
	}
	switch {
	case whole:
		return baseline.LoadInConflict(module, unmerged)
	case len(unmerged) > 0:
		rule := strings.TrimSuffix(unmerged[0], ".yaml")
		return nil, fmt.Errorf("%s: %w", escape.Text(filepath.Join(baseline.Path(module), filepath.FromSlash(unmerged[0]))), baseline.ConflictOf(rule))
	}
	return baseline.Load(module)
}

// packagesOf returns targets with the package of a file in its place: moves within the
// package tell which findings are old. covers narrows the numbers to the file again.
func packagesOf(dir string, targets []string) []string {
	out := slices.Clone(targets)
	for i, t := range out {
		file := t
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if fi, err := os.Stat(file); err != nil || fi.IsDir() {
			continue
		}
		out[i] = filepath.Dir(t)
		if filepath.IsLocal(out[i]) { // go would take it for an import path
			out[i] = "./" + filepath.ToSlash(out[i])
		}
	}
	return out
}

// targetModules returns the directories of the modules that targets name by path, for
// a command in dir.
func targetModules(dir string, targets *engine.Targets) []string {
	patterns := targets.Patterns()
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	var out []string
	for _, p := range patterns {
		from, _ := splitPattern(dir, p)
		if module, err := baseline.ModuleRoot(from); err == nil && !slices.Contains(out, module) {
			out = append(out, module)
		}
	}
	return out
}

// recordUpdate finds the numbers that the records of some modules should have.
type recordUpdate struct {
	lookup *config.Lookup
	config string // --config
	stderr io.Writer
	// targets are the packages to lint, and named what the user wrote, which can be
	// single files of them.
	targets, named *engine.Targets
	// only are the rules of --rules, and none for all.
	only    []string
	modules []*moduleUpdate
	now     *engine.Result
	// change is what the change did, and nil without the code before it, of which
	// noBase then says why.
	change *comparison
	noBase error
	// dropOff: entries of rules that are off go too.
	dropOff bool
	// based: the user said what to compare with.
	based bool
}

// moduleUpdate is what becomes of the record of one module.
type moduleUpdate struct {
	*recordUpdate
	dir     string
	record  *baseline.Record
	want    baseline.Counts
	refused []report.Issue
	// unprintable are the other findings whose entry no record can have.
	unprintable []report.Issue
	// dropped are the numbers that dropOff took out, by rule, and unknown those of
	// rules that this golyze does not have.
	dropped, unknown map[string]int
	// uncommitted are the numbers of refused violations that only the working tree had
	// recorded, by rule.
	uncommitted map[string]int
	// untold are the numbers of entries whose file is not there and may only be left out
	// of the working tree, which git does not tell for the reason in whyUntold.
	untold    baseline.Counts
	whyUntold error
	// gone is how many violations the record keeps that the run saw are gone, since
	// the change did not touch their code.
	gone int
}

// lint lints the modules, those of the targets included, and, if there is one, the
// state before the change.
func (u *recordUpdate) lint(o engine.Options, since newFlag, modules []string) error {
	c, err := runChanged(o, since, false)
	if _, ok := errors.AsType[*changed.ReferenceError](err); ok && since.rev == "" {
		for _, m := range modules {
			if r, _ := since.load(m); r != nil && len(r.Conflicts) > 0 {
				return fmt.Errorf("%s: cannot resolve the conflict without the record from before the change: %w", escape.Text(r.Conflicts[0]), err)
			}
		}
		u.noBase = err
		o.Compare = true
		// The numbers are those of whole packages.
		var whole []string
		for _, m := range modules {
			whole = append(whole, below(o.Dir, m))
		}
		u.now, _, err = lintWhole(o, whole, u.targets.Patterns())
		return err
	}
	if err != nil {
		return err
	}
	u.change, u.now = c, c.now
	for _, e := range c.before {
		fmt.Fprintf(u.stderr, "golyze: at %s: %s\n", c.reference.Name, printableLines(e, "  "))
	}
	return nil
}

// writeUnmatched names the globs that match no file, as golyze run of the same targets
// does. u.now has the whole module, and a glob can be about what the targets leave out.
func (u *recordUpdate) writeUnmatched(rel func(string) string) error {
	var dirs, paths []string
	for module, in := range u.now.Packages {
		for _, d := range in {
			ok, err := u.targets.CoversFile(filepath.Join(d, "_.go"))
			if err != nil {
				return err
			}
			if !ok {
				continue
			}
			dirs = append(dirs, d)
			for _, path := range []string{u.lookup.Path(d), u.lookup.GoModPath(module)} {
				if path != "" && !slices.Contains(paths, path) {
					paths = append(paths, path)
				}
			}
		}
	}
	writeUnmatched(u.stderr, u.lookup.Unmatched(paths, dirs), rel)
	return nil
}

// findModules finds which of modules to update, and their numbers. records are those
// that were read already, and all of them are updated with every. from is where golyze runs.
func (u *recordUpdate) findModules(from string, records map[string]*baseline.Record, modules []string, every bool) error {
	for _, dir := range modules {
		var record *baseline.Record
		for named, r := range records {
			if pathname.Same(named, dir) {
				record = r
			}
		}
		if record == nil {
			if every {
				continue
			}
			// An import path can name a module of the workspace too.
			in, err := reaches(u.targets, u.now, dir)
			if err != nil {
				return err
			}
			if !in {
				continue
			}
			if record, err = loadToUpdate(from, dir, false); err != nil {
				return err
			}
		}
		m := &moduleUpdate{recordUpdate: u, dir: dir, record: record}
		if err := m.numbers(); err != nil {
			return err
		}
		u.modules = append(u.modules, m)
	}
	if len(u.modules) == 0 {
		return fmt.Errorf("go did not list the module in %s", strings.Join(slices.Sorted(maps.Keys(records)), ", "))
	}
	return nil
}

// covers reports whether the command is about an entry: about its rule, and its file,
// which may be gone.
func (u *moduleUpdate) covers(e baseline.Entry) (bool, error) {
	if !u.has(e.Rule) {
		return false, nil
	}
	return u.named.CoversFile(e.PathIn(u.dir))
}

// has reports whether the command is about a rule.
func (u *recordUpdate) has(rule string) bool {
	return len(u.only) == 0 || slices.Contains(u.only, rule)
}

// checkRules returns an error for a rule of --rules that no golyze here and no record
// has.
func (u *recordUpdate) checkRules(dir string) error {
	start, _ := u.lookup.In(dir)
	for _, id := range u.only {
		if slices.ContainsFunc(u.modules, func(m *moduleUpdate) bool { return m.record.Violations.Totals()[id] > 0 }) {
			continue
		}
		if err := knownRule(configsOf(u.lookup, start, u.now), id, u.now, u.stderr); err != nil {
			return fmt.Errorf("--rules: %w", err)
		}
	}
	return nil
}

// numbers finds what to record, and what not.
func (u *moduleUpdate) numbers() error {
	if u.change != nil {
		committed, err := u.committed()
		if err != nil {
			return err
		}
		for _, is := range u.change.wrote {
			module, e, ok := u.now.EntryOf(is)
			if !ok || module != u.dir {
				continue
			}
			if ok, err := u.covers(e); err != nil {
				return err
			} else if !ok {
				continue
			}
			if ok, err := committed(e, is); err != nil {
				return err
			} else if !ok {
				u.refused = append(u.refused, is)
			}
		}
	}
	refused := (&engine.Result{Kept: engine.Kept{Issues: u.refused, ModuleDirs: u.now.ModuleDirs}}).Entries()[u.dir]
	found, there := u.now.Entries()[u.dir], u.now.StillThere()[u.dir]
	u.want = maps.Clone(u.record.Violations)
	for e, n := range found {
		if e.Printable() {
			u.want[e] = max(u.want[e], n-refused[e])
		}
	}
	if err := u.findUnprintable(); err != nil {
		return err
	}
	totals, missing := there.Totals(), u.now.Missing(u.dir)
	whole := u.change == nil || u.change.diff.Empty()
	unknown := map[string]bool{}
	for rule := range u.record.Violations.Totals() {
		unknown[rule] = totals[rule] == 0 && !u.exists(rule)
	}
	if err := u.resolvable(totals); err != nil {
		return err
	}
	u.unknown = map[string]int{}
	leftOut := u.leftOut()
	gone := baseline.Counts{}
	for e, n := range u.record.Violations {
		left := there[e] - refused[e]
		if !whole && totals[e.Rule] > 0 && left < n {
			lower := u.change.edits.Left(u.dir, e, n, left)
			if !unknown[e.Rule] && !missing(e) {
				if hidden, err := leftOut().Has(u.dir, e); !hidden && err == nil {
					gone[e] = lower - left
				}
			}
			left = lower
		}
		if unknown[e.Rule] {
			ok, err := u.covers(e)
			if err != nil {
				return err
			}
			if ok {
				u.unknown[e.Rule] += n
			}
		}
		switch {
		case unknown[e.Rule] && baseline.IsLocal(e.Rule):
			delete(u.want, e)
		case unknown[e.Rule]:
		case left >= n, missing(e), u.hides(leftOut(), e):
		case left == 0:
			delete(u.want, e)
		default:
			u.want[e] = left
		}
	}
	u.dropped = map[string]int{}
	if u.dropOff {
		reach := u.now.Reach(u.dir)
		for e := range u.record.Violations {
			if u.want[e] == 0 || there[e] > 0 || unknown[e.Rule] || reach(e) != engine.RuleOff {
				continue
			}
			if ok, err := u.covers(e); err != nil {
				return err
			} else if ok && !u.hides(leftOut(), e) {
				u.dropped[e.Rule] += u.want[e]
				delete(u.want, e)
			}
		}
	}
	for e, n := range gone {
		if ok, err := u.covers(e); err != nil {
			return err
		} else if ok {
			u.gone += n
		}
	}
	// What the targets leave out stays as it is.
	for e := range maps.Keys(maps.Clone(u.want)) {
		if ok, err := u.covers(e); err != nil {
			return err
		} else if !ok {
			u.want[e] = u.record.Violations[e]
		}
	}
	for e, n := range u.record.Violations {
		if _, kept := u.want[e]; !kept {
			if ok, err := u.covers(e); err != nil {
				return err
			} else if !ok {
				u.want[e] = n
			}
		}
	}
	for e := range maps.Keys(maps.Clone(u.untold)) {
		if ok, err := u.covers(e); err != nil {
			return err
		} else if !ok {
			delete(u.untold, e)
		}
	}
	maps.DeleteFunc(u.want, func(_ baseline.Entry, n int) bool { return n == 0 })
	var err error
	u.uncommitted, err = u.takenOut(refused)
	return err
}

// findUnprintable finds the findings that are not recorded only because of the name of
// their file.
func (u *moduleUpdate) findUnprintable() error {
	for _, is := range report.Distinct(u.now.Issues) {
		module, e, ok := u.now.EntryOf(is)
		if !ok || module != u.dir || is.Suppressed || e.Printable() || slices.Contains(u.refused, is) {
			continue
		}
		if ok, err := u.covers(e); err != nil {
			return err
		} else if ok {
			u.unprintable = append(u.unprintable, is)
		}
	}
	return nil
}

// takenOut returns, by rule, how many of the refused violations the record had and the one
// in the last commit, or in those of a merge or rebase in progress, does not, as after golyze
// baseline update --base on a release branch. Once committed, they would have been kept.
func (u *moduleUpdate) takenOut(refused baseline.Counts) (map[string]int, error) {
	out := baseline.Counts{}
	var commits []baseline.Counts
	for e, n := range refused {
		had := u.record.Violations[e]
		if had <= u.want[e] {
			continue
		}
		if commits == nil {
			heads, err := u.change.repo.Sides()
			if err != nil {
				return nil, err
			}
			for _, head := range heads {
				commits = append(commits, u.change.edits.RecordIn(head, u.dir))
			}
		}
		if slices.ContainsFunc(commits, func(c baseline.Counts) bool { return c == nil }) {
			break // it cannot be told
		}
		kept := u.want[e]
		for _, in := range commits {
			kept = max(kept, in[e])
		}
		if n = min(n, had-kept); n > 0 {
			out[e] = n
		}
	}
	return out.Totals(), nil
}

// resolvable returns an error when a file in the conflict of a merge is of a rule that
// only another golyze can have. totals are the numbers in the code, by rule.
func (u *moduleUpdate) resolvable(totals map[string]int) error {
	for _, path := range u.record.Conflicts {
		rule, err := u.record.RuleOf(path)
		if err != nil {
			return fmt.Errorf("%s: %w", escape.Text(path), err)
		}
		if !baseline.IsLocal(rule) && totals[rule] == 0 && !u.exists(rule) {
			return fmt.Errorf("%s: cannot resolve the conflict, since golyze %s has no such rule: %s", escape.Text(path), version(), baseline.HowToResolveUnknown)
		}
	}
	return nil
}

// committed returns a function that reports whether the commits of the change have
// recorded a finding that the change wrote, as on a release branch. In a merge that is not
// committed yet, those of each side count: the merge commit will have them all. In a
// rebase, so do those up to the one that it stopped at.
func (u *moduleUpdate) committed() (func(baseline.Entry, report.Issue) (bool, error), error) {
	heads, err := u.change.repo.Sides()
	if err != nil {
		return nil, err
	}
	var sides []func(baseline.Entry, report.Issue) (bool, error)
	for _, head := range heads {
		parted := ""
		if len(heads) > 1 {
			if parted, err = u.change.repo.MergeBase(head, u.change.reference.Commit); err != nil {
				return nil, err
			}
		}
		sides = append(sides, u.committedIn(head, parted))
	}
	return func(e baseline.Entry, is report.Issue) (bool, error) {
		in := false
		for _, side := range sides {
			// All count it, since the same finding can be in several.
			ok, err := side(e, is)
			if err != nil {
				return false, err
			}
			in = in || ok
		}
		return in, nil
	}, nil
}

// committedIn is committed for the commits up to head: they left the entry of a finding
// with a number that neither the code before the change nor the old findings of the entry
// account for, and the code is as it was in the last of them that changed the record of
// the rule. When its declaration was renamed or moved since then, that is the entry from
// before. It takes one from the number for each finding. parted is for recordedBefore.
func (u *moduleUpdate) committedIn(head, parted string) func(baseline.Entry, report.Issue) (bool, error) {
	type numbers struct {
		before, record, old, taken baseline.Counts
		raised                     map[string]bool // the rules with a higher number
	}
	all := sync.OnceValue(func() numbers {
		n := numbers{before: u.recordedBefore(parted), record: u.change.edits.RecordIn(head, u.dir), old: u.oldFindings(), taken: baseline.Counts{}, raised: map[string]bool{}}
		for e := range n.record {
			if n.before != nil && n.record[e] > n.before[e] {
				n.raised[e.Rule] = true
			}
		}
		return n
	})
	since := map[string]*changed.Edits{} // by rule, nil without such a commit
	return func(e baseline.Entry, is report.Issue) (bool, error) {
		n := all()
		if !n.raised[e.Rule] {
			return false, nil
		}
		edits, ok := since[e.Rule]
		if !ok {
			var err error
			if edits, err = u.change.repo.EditsSinceLast(u.change.reference, head, filepath.Join(baseline.Path(u.dir), filepath.FromSlash(e.Rule)+".yaml")); err != nil {
				return false, err
			}
			since[e.Rule] = edits
		}
		if edits == nil || edits.Wrote(is) {
			return false, nil
		}
		in := e
		if was, ok := edits.MovedFrom(u.dir, e); ok && n.record[e] <= n.before[e] {
			in = was
		}
		// An update records the old findings of an entry also when it refuses a new one
		// beside them, as of a rule that the change turned on. Without them, the higher
		// number would be taken for that of the refused one.
		if n.record[in]-max(n.before[in], n.old[e])-n.taken[in] <= 0 {
			return false, nil
		}
		n.taken[in]++
		return true, nil
	}
}

// recordedBefore returns the numbers that the commits of the change started from, or nil
// when they cannot be read. In a merge, parted is where a side left the default branch, if
// that is one commit. It can be before the reference, and the side still has the numbers of
// what the default branch fixed since. Its commits did not record these.
func (u *moduleUpdate) recordedBefore(parted string) baseline.Counts {
	before := u.change.edits.RecordBefore(u.dir)
	if before == nil || parted == "" {
		return before
	}
	then := u.change.edits.RecordIn(parted, u.dir)
	if then == nil {
		return nil
	}
	before = maps.Clone(before)
	for e, n := range then {
		before[e] = max(before[e], n)
	}
	return before
}

// oldFindings counts, by entry, the findings in the code that the change did not write.
func (u *moduleUpdate) oldFindings() baseline.Counts {
	wrote := (&engine.Result{Kept: engine.Kept{Issues: u.change.wrote, ModuleDirs: u.now.ModuleDirs}}).Entries()[u.dir]
	old := baseline.Counts{}
	for e, n := range u.now.Entries()[u.dir] {
		old[e] = n - wrote[e]
	}
	return old
}

// leftOut returns the files that git tracks and the working tree does not have, as in
// a sparse checkout.
func (u *moduleUpdate) leftOut() func() *changed.LeftOut {
	if u.change != nil {
		return sync.OnceValue(u.change.repo.LeftOut)
	}
	return sync.OnceValue(func() *changed.LeftOut { return changed.LeftOutOf(u.dir) })
}

// hides reports whether an entry that would go stays, since its code is in one of the
// files that the working tree leaves out, or git does not tell.
func (u *moduleUpdate) hides(leftOut *changed.LeftOut, e baseline.Entry) bool {
	hidden, err := leftOut.Has(u.dir, e)
	if err != nil {
		if u.untold == nil {
			u.untold = baseline.Counts{}
		}
		u.untold[e], u.whyUntold = u.record.Violations[e], err
	}
	return hidden || err != nil
}

// writeUntold says which numbers stay only because git does not answer.
func (u *moduleUpdate) writeUntold(w io.Writer, rel func(string) string) {
	if len(u.untold) == 0 {
		return
	}
	var files []string
	for e := range u.untold {
		files = append(files, escape.Text(rel(e.PathIn(u.dir))))
	}
	slices.Sort(files)
	files = slices.Compact(files)
	const most = 3
	more := ""
	if n := len(files) - most; n > 0 {
		files, more = files[:most], fmt.Sprintf(" and %d more", n)
	}
	fmt.Fprintf(w, "kept %s in files that are not there, since git does not tell whether a sparse checkout leaves them out: %s%s\n\t%s\nnext: make git work here, and run this command again\n",
		count(u.untold.Total(), "recorded finding"), strings.Join(files, ", "), more, printableLines(u.whyUntold.Error(), "\t"))
}

// exists reports whether there is a rule, on or off. One of which golyze cannot tell
// exists.
func (u *moduleUpdate) exists(rule string) bool {
	start, _ := u.lookup.In(u.dir)
	if _, unknown := errors.AsType[unknownRule](knownRule(configsOf(u.lookup, start, u.now), rule, u.now, u.stderr)); !unknown {
		return true
	}
	// Without a configuration, no rule of .golyze/rules is known.
	name, local := strings.CutPrefix(rule, "local/")
	for dir := u.dir; local; dir = filepath.Dir(dir) {
		if mods := engine.GoModules([]string{filepath.Join(dir, ".golyze", "rules")}); len(mods) > 0 {
			if names, err := goRuleNames(mods, u.stderr); err != nil || slices.Contains(names, name) {
				return true
			}
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil || dir == filepath.Dir(dir) {
			break
		}
	}
	return false
}

// undecided returns the entries of a module above its record of which golyze cannot
// tell whether the change wrote them. With one, golyze baseline update writes nothing.
func (c *comparison) undecided(module string, above baseline.Counts) []baseline.Entry {
	var out []baseline.Entry
	for _, is := range c.untold {
		in, e, ok := c.now.EntryOf(is)
		if ok && in == module && above[e] > 0 && c.edits.Wrote(is) && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}

// allowed returns an error when there is something to record of which golyze cannot
// tell whether the change wrote it.
func (u *recordUpdate) allowed(rel func(string) string) error {
	n := 0
	var dirs []string // of the packages that were not compared
	lacked := ""      // a module that one of them needs
	for _, m := range u.modules {
		above := m.record.Above(m.want)
		if u.noBase != nil {
			n += above.Total()
			continue
		}
		for _, e := range u.change.undecided(m.dir, above) {
			n += above[e]
			dir := filepath.Join(m.dir, filepath.FromSlash(e.Dir))
			dirs = append(dirs, escape.Text(rel(dir)))
			lacked = cmp.Or(lacked, u.change.lackedBefore(dir))
		}
	}
	if n == 0 {
		return nil
	}
	are := "are"
	if n == 1 {
		are = "is"
	}
	why := u.noBase
	if why == nil && lacked != "" {
		why = fmt.Errorf("go could not download %s, which the code at %s needs; run %s, and this command again", escape.Text(lacked), u.change.reference.Name, downloadOf(lacked))
	}
	if why == nil {
		slices.Sort(dirs)
		dirs = slices.Compact(dirs)
		do := "does"
		if len(dirs) > 1 {
			do = "do"
		}
		why = fmt.Errorf("%s %s not type-check at %s; to record there, pass those packages as targets and a --base where they type-check", strings.Join(dirs, ", "), do, u.change.reference.Name)
	}
	return fmt.Errorf("%s %s not in the record, and golyze cannot tell whether a change wrote the code, so nothing was written: %w", count(n, "finding"), are, why)
}

// outside returns the findings that golyze run reports and no record can hold, since
// their file is in none of the modules, each with why. o are the options of the run.
func (u *recordUpdate) outside(o engine.Options) ([]report.Issue, error) {
	unrecordable := func(issues []report.Issue) []report.Issue {
		return slices.DeleteFunc(slices.Clone(issues), func(is report.Issue) bool {
			if is.Linter == "typecheck" || !u.has(is.Rule) || is.Level != config.Error.String() && is.Level != config.Warning.String() {
				return true
			}
			_, _, ok := u.now.EntryOf(is)
			return ok
		})
	}
	found := unrecordable(u.now.Issues)
	if len(found) == 0 {
		return nil, nil
	}
	// The run had all of each module, and a finding outside them does not tell
	// which package it is of, so that only a run of the targets alone can.
	if patterns := u.targets.Patterns(); len(patterns) > 0 {
		o.Patterns, o.Compare, o.Warn, o.Progress = patterns, true, io.Discard, false
		res, err := engine.Run(o)
		if err != nil {
			return nil, err
		}
		if len(res.Errors) > 0 {
			return nil, errors.Join(res.Errors...)
		}
		if found = unrecordable(res.Issues); len(found) == 0 {
			return nil, nil
		}
	}
	found = report.Finish(found)
	// A finding of a dependency that is a target says which one to leave out.
	targets := map[string][]string{}
	for _, p := range u.targets.Patterns() {
		dirs, err := load.Dirs(load.Options{Dir: o.Dir, Patterns: []string{p}, Tags: u.now.Tags})
		if err != nil {
			return nil, err
		}
		targets[p] = dirs
	}
	modcache := load.ModCacheOf(load.ReadGoEnv(load.Options{Dir: o.Dir}))
	for i, is := range found {
		at := slices.IndexFunc(u.targets.Patterns(), func(p string) bool {
			return slices.ContainsFunc(targets[p], func(d string) bool { return pathname.Same(d, is.Place.Dir) })
		})
		next := "fix the code that causes it, or ask the user whether to turn " + escape.Text(is.Rule) + " off"
		if report.AboutGolyze(is.Linter, is.Rule) {
			next = "fix the code"
		}
		why := "since a record has only the findings in its module, and this file is outside"
		if at >= 0 {
			p := escape.Text(u.targets.Patterns()[at])
			why = "since no record that this command can update has " + p
			next = "fix the code, or leave " + p + " out of the targets"
			// Nobody edits a dependency there.
			if modcache.Holds(is.Place.Dir) {
				next = "leave " + p + " out of the targets"
			}
		}
		found[i].AddNote("not recorded, " + why + "\nnext: " + next)
	}
	return found, nil
}

// updateResult is what became of the records.
type updateResult struct {
	updates []*baseline.Update // of each module
	outside []report.Issue     // the findings that are in none of them
	ignored []ignoredFile      // those of which newlyIgnored tells
	others  []load.OtherBuild  // the files of other builds
}

// write prints what became of the records, and returns the exit code. dir is where
// golyze runs.
func (u *recordUpdate) write(w io.Writer, dir string, done updateResult) int {
	rel := relativeTo(dir)
	var refused []report.Issue
	for _, m := range u.modules {
		refused = append(refused, m.refused...)
	}
	lost := u.lostEntries(rel)
	for i, is := range refused {
		why := "since the code is new or edited since " + escape.Text(u.change.reference.Name)
		next := "fix the code, or add a //golyze:ignore comment with a reason"
		switch {
		case report.AboutGolyze(is.Linter, is.Rule) && is.Rule != linters.ForeignSuppression:
			next = "fix the code"
		case !report.CanIgnore(is.Pos.Filename):
			next = "fix the code, or turn the rule off for the file under overrides in .golyze.yaml, since no comment suppresses there"
		}
		if l, ok := lost[is]; ok {
			why += ", but the record had it for the same code until " + l.until
			next = "if this change reverts " + l.until + ", " + l.edit + ", and run this command again; if not, " + next
		}
		refused[i].AddNote("not recorded, " + why + "\nnext: " + next)
	}
	for _, m := range u.modules {
		for _, is := range m.unprintable {
			next := "rename the file, fix the code, or add a //golyze:ignore comment with a reason"
			if report.AboutGolyze(is.Linter, is.Rule) && is.Rule != linters.ForeignSuppression {
				next = "rename the file, or fix the code"
			}
			is.AddNote("not recorded, since the name of the file has a character that cannot be printed\nnext: " + next)
			refused = append(refused, is)
		}
	}
	refused = append(refused, done.outside...)
	report.WriteText(w, refused, rel)
	for _, m := range u.modules {
		in := ""
		if len(u.modules) > 1 {
			in = " in " + escape.Text(rel(m.dir))
		}
		m.writeRules(w, in, rel)
	}
	for _, m := range u.modules {
		m.writeUntold(w, rel)
	}
	u.writeForeign(w)
	writeIgnoredFiles(w, done.ignored, rel, newRanWith(dir, u.config, u.now.Tags))
	written := map[string][]string{}
	for i, m := range u.modules {
		written[m.dir] = done.updates[i].Paths()
	}
	writeIgnoredRecord(w, dir, written)
	u.writeResolved(w, rel)
	u.writeCompared(w)
	u.writeUncommitted(w)
	noteLeftOut(u.now.Issues, u.now.Tags, shownFrom(dir), tagsForRun(u.now, shownFrom(dir)))
	code := unrecorded{u.now}.writeUnrecordable(u.stderr, rel)
	if code == 0 { // or the errors come first
		if first, rest, from := u.toCheck(done.others); len(first)+len(rest) > 0 {
			files, builds := describeOtherBuilds(first, rest, shownFrom(dir))
			until := "unless it already ran for that build on this code: once for each build is enough, but after a run that takes findings out of the record, run it once more for the other builds"
			if len(from) > 0 {
				until = "also if it ran for that build before: this run took out findings that another build may still have" + u.betweenBuilds(from)
			}
			fmt.Fprintf(w, "not checked: %s\nnext: where golyze checks another build too, as CI may do, run this command there, or here with %s, %s\n", files, builds, until)
		}
	}
	switch n := len(refused); {
	case n == 1:
		fmt.Fprintln(w, "golyze: fail: 1 finding was not recorded")
	case n > 1:
		fmt.Fprintf(w, "golyze: fail: %d findings were not recorded\n", n)
	case code != 0 && !(unrecorded{u.now}).hides():
		fmt.Fprintln(w, "golyze: fail: errors in the code are not recorded")
	case code != 0:
		fmt.Fprintln(w, "golyze: fail: errors in the code hide other findings")
	default:
		gone := 0
		for _, m := range u.modules {
			gone += m.gone
		}
		switch gone {
		case 0:
			of := ""
			if len(done.others) > 0 {
				of = " of this build, which leaves out " + countFiles(done.others)
			}
			fmt.Fprintf(w, "golyze: pass: the record matches the code%s\n", of)
		case 1:
			fmt.Fprintln(w, "golyze: pass: recorded what the change did; 1 recorded finding is gone from other code")
		default:
			fmt.Fprintf(w, "golyze: pass: recorded what the change did; %d recorded findings are gone from other code\n", gone)
		}
	}
	if len(refused) > 0 {
		return max(code, 1)
	}
	return code
}

// writeForeign says what to do about recorded comments of golangci-lint or staticcheck: in a
// repository that keeps such a linter, each new one would fail golyze run.
func (u *recordUpdate) writeForeign(w io.Writer) {
	if !slices.ContainsFunc(u.modules, func(m *moduleUpdate) bool {
		return m.want.Totals()[linters.ForeignSuppression] > m.record.Violations.Totals()[linters.ForeignSuppression]
	}) {
		return
	}
	fmt.Fprintf(w, "golyze run reports each new comment for golangci-lint or staticcheck, such as //nolint; if the repository keeps that linter, list its comments in the option allow of %s: golyze explain %[1]s describes it\n", linters.ForeignSuppression)
}

// writeCompared says, after a refusal, how to compare with another commit than the
// merge base with the default branch, since the change may have started elsewhere. With
// HEAD as the base, the refused code is not committed, so that no commit has it.
func (u *recordUpdate) writeCompared(w io.Writer) {
	if u.based || !slices.ContainsFunc(u.modules, func(m *moduleUpdate) bool { return len(m.refused) > 0 }) {
		return
	}
	ref := u.change.reference
	if head, err := u.change.repo.Reference("HEAD"); err != nil || head.Commit == ref.Commit {
		return
	}
	fmt.Fprintf(w, "compared with %s, the merge base with %s; if this change started from another commit, as on a release branch, pass that one with --base REV\n", ref.Commit[:min(len(ref.Commit), 12)], escape.Text(ref.Name))
}

// writeUncommitted says how to keep refused violations that were in the record and not
// in a commit. With HEAD as the base, the code is not committed either, and no base
// records it.
func (u *recordUpdate) writeUncommitted(w io.Writer) {
	if !slices.ContainsFunc(u.modules, func(m *moduleUpdate) bool { return len(m.uncommitted) > 0 }) {
		return
	}
	if head, err := u.change.repo.Reference("HEAD"); err != nil || head.Commit == u.change.reference.Commit {
		return
	}
	fmt.Fprintln(w, "if golyze baseline update --base REV recorded what was taken out, run that again, and commit the record before the next update")
}

// toCheck returns those of the files of other builds that can have something to record
// or to lower: those that the change touched or whose package lost some of its record
// here, and the rest when the change edited a configuration or this found more in old
// code, as with a rule that was turned on. In other runs the rest would be the same list
// each time. from are the files of which this took out what another build can still have,
// also one that was recorded before.
func (u *recordUpdate) toCheck(others []load.OtherBuild) (first, rest []load.OtherBuild, from []string) {
	if len(others) == 0 {
		return nil, nil, nil
	}
	var notChecked []string
	all := false
	if u.change != nil {
		notChecked = u.change.notChecked
		all = slices.ContainsFunc(u.now.Configs, func(path string) bool { return u.change.repo.Differs(u.change.reference, path) })
	}
	loweredIn, inAssembly := map[string]bool{}, map[string]bool{} // by directory
	lower := func(m *moduleUpdate, e baseline.Entry) {
		dir := pathname.Real(filepath.Join(m.dir, filepath.FromSlash(e.Dir)))
		from = append(from, filepath.Join(dir, filepath.Base(e.PathIn(m.dir))))
		loweredIn[dir] = true
		inAssembly[dir] = inAssembly[dir] || report.IsAssembly(e.FileName())
	}
	for _, m := range u.modules {
		more, fewer, _ := m.changes()
		all = all || more.Total() > 0
		reach := u.now.Reach(m.dir)
		for e, n := range fewer {
			// No build reports a rule that is off or gone.
			if n > 0 && m.unknown[e.Rule] == 0 && reach(e) != engine.RuleOff {
				lower(m, e)
			}
		}
		for e := range m.record.Violations {
			// It was the number of the builds together.
			if e.Older() && m.want[e] == 0 && m.unknown[e.Rule] == 0 && reach(e) != engine.RuleOff {
				lower(m, e)
			}
		}
	}
	for _, o := range others {
		in := loweredIn
		if report.IsAssembly(o.File) { // which has nothing that moves to or from Go code
			in = inAssembly
		}
		if in[pathname.Real(filepath.Dir(o.File))] || slices.ContainsFunc(notChecked, func(f string) bool { return pathname.Same(f, o.File) }) {
			first = append(first, o)
		} else if all {
			rest = append(rest, o)
		}
	}
	return first, rest, from
}

// betweenBuilds says what to do when each update takes out what another build finds in
// a file that both have, since no record then has the findings of both. from are the
// files that this one took findings out of.
func (u *recordUpdate) betweenBuilds(from []string) string {
	how := ""
	for _, file := range from {
		if filepath.Ext(file) != ".go" {
			continue // no comment suppresses there, and no build has a go.mod of its own
		}
		if c, err := u.lookup.In(filepath.Dir(file)); err == nil && c.LevelFor(linters.UnusedSuppression, file) > config.Shadow {
			// The comment suppresses nothing in the other build, which reports that.
			return "; if the builds keep taking out each other's findings, move the code of such a finding to a file of its build"
		}
		how = "; if the builds keep taking out each other's findings, write //golyze:ignore with a reason at such a finding, or move its code to a file of its build"
	}
	return how
}

// writeResolved names the files that were in the conflict of a merge.
func (u *recordUpdate) writeResolved(w io.Writer, rel func(string) string) {
	var files []string
	for _, m := range u.modules {
		for _, path := range m.record.Conflicts {
			files = append(files, rel(path))
		}
	}
	if len(files) == 0 {
		return
	}
	ref := u.change.reference
	from := ref.Commit[:min(len(ref.Commit), 12)]
	if !strings.HasPrefix(ref.Commit, ref.Name) {
		from += " (" + escape.Text(ref.Name) + ")"
	}
	fmt.Fprintf(w, "resolved the conflict in the record: took the numbers of %s, and applied what the change did\nnext: %s\n", from, escape.NewCommand("git", "add").QuotedPaths(files...))
}

// writeRules prints how the numbers of each rule changed. in names the module when
// there are several.
func (u *moduleUpdate) writeRules(w io.Writer, in string, rel func(string) string) {
	before, after := u.record.Violations.Totals(), u.want.Totals()
	moreIn, fewerIn, movedIn := u.changes()
	more, fewer, moved := moreIn.Totals(), fewerIn.Totals(), movedIn.Totals()
	rules := maps.Clone(before)
	maps.Copy(rules, after)
	for _, rule := range slices.Sorted(maps.Keys(rules)) {
		var parts []string
		switch n := u.unknown[rule]; {
		case n > 0 && baseline.IsLocal(rule):
			fmt.Fprintf(w, "%s: %d dropped, since no rule has this ID%s\n", escape.Text(rule), n, in)
			continue
		case n > 0:
			file := filepath.Join(baseline.Path(u.dir), filepath.FromSlash(rule)+".yaml")
			fmt.Fprintf(w, "%s: kept %s%s, since golyze %s has no such rule; only if golyze removed the rule, delete %s\n", escape.Text(rule), count(n, "recorded finding"), in, version(), escape.Text(rel(file)))
			continue
		}
		if n := more[rule]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d more", n))
		}
		dropped, uncommitted := u.dropped[rule], u.uncommitted[rule]
		if n := fewer[rule] - dropped - uncommitted; n > 0 {
			parts = append(parts, fmt.Sprintf("%d fewer", n))
		}
		if uncommitted > 0 {
			parts = append(parts, fmt.Sprintf("%d taken out that %s not committed", uncommitted, map[bool]string{true: "was", false: "were"}[uncommitted == 1]))
		}
		if n := moved[rule]; n > 0 && len(parts) == 0 {
			parts = append(parts, fmt.Sprintf("%d moved", n))
		}
		if dropped > 0 {
			parts = append(parts, fmt.Sprintf("%d dropped where the rule is off", dropped))
		}
		if after[rule] == 0 && uncommitted == 0 {
			if dropped == 0 {
				parts = nil
			}
			parts = append(parts, "no recorded violations left")
		}
		if len(parts) > 0 {
			fmt.Fprintf(w, "%s: %s%s\n", escape.Text(rule), strings.Join(parts, ", "), in)
		}
	}
}

// changes returns, by entry, how many violations the record has more and fewer than
// before, without those of declarations that were renamed or moved, which moved has.
func (u *moduleUpdate) changes() (more, fewer, moved baseline.Counts) {
	more, fewer, moved = baseline.Counts{}, baseline.Counts{}, baseline.Counts{}
	for e, n := range u.record.Violations {
		if n > u.want[e] {
			fewer[e] = n - u.want[e]
		}
	}
	above := u.record.Above(u.want)
	// Two new entries can want the place of the same old one.
	for _, e := range slices.SortedFunc(maps.Keys(above), baseline.Entry.Compare) {
		n := above[e]
		was := []baseline.Entry{e.Anywhere()} // of an older golyze
		if u.change != nil {
			if old, ok := u.change.edits.MovedFrom(u.dir, e); ok {
				was = append(was, old, old.Anywhere())
			}
		}
		for _, old := range was {
			if same := min(n, fewer[old]); same > 0 {
				moved[e] += same
				fewer[old] -= same
				n -= same
			}
		}
		more[e] = n
	}
	return more, fewer, moved
}

// writeFewer says how many recorded violations are gone and golyze baseline update would
// take out: all when no Go file is changed, and else those of the declarations that the
// change edited, removed or moved. renamed is that of renamedFiles: without the settings of
// one, a second command would take a renamed declaration out of the record and not put it
// back. What is gone in this build can still be there in another one, and nothing here tells
// the two apart. all is for a list of the record: it also tells of what the command leaves
// in it, and of what it takes out without the code before the change.
func writeFewer(w io.Writer, of engine.OfBaseline, updates *updateCommands, renamed map[string][]string, all bool) {
	for _, module := range slices.Sorted(maps.Keys(of.Fewer)) {
		record, err := baseline.Load(module)
		if err != nil {
			continue // the run has said so
		}
		update := updates.in(module)
		edits, known := update.edits()
		if !known && !all {
			continue
		}
		n, older, elsewhere, kept := 0, 0, 0, 0
		var other load.OtherBuild
		files := slices.Clone(renamed[module])
		for _, entry := range slices.Sorted(maps.Keys(of.Fewer[module])) {
			less := of.Fewer[module][entry]
			if e, err := baseline.ParseEntry(entry); err == nil {
				// golyze baseline update keeps these.
				if _, unknown := linters.Lookup(e.Rule); unknown != nil && !baseline.IsLocal(e.Rule) {
					continue
				}
				recorded := record.Violations[e]
				if e.Older() {
					older += recorded
					continue
				}
				left := recorded - less
				if edits != nil {
					left = edits.Left(module, e, recorded, left)
				}
				kept += left - (recorded - less)
				if left == recorded {
					continue
				}
				n += recorded - left
				files = append(files, e.PathIn(module))
				if b, ok := of.Beside[module][entry]; ok {
					elsewhere += recorded - left
					if other.Env == nil && other.Tags == nil {
						other = b
					}
				}
			}
		}
		if all && kept > 0 {
			are, them := "are", "them"
			if kept == 1 {
				are, them = "is", "it"
			}
			fmt.Fprintf(w, "%s %s gone from code that this change did not edit, so %s keeps %s; there is nothing to do\n", count(kept, "recorded finding"), are, baseline.UpdateCommand(), them)
		}
		if older == 0 && n == 0 {
			continue
		}
		are, they, them := "are", "they", "them"
		if n == 1 {
			are, they, them = "is", "it", "it"
		}
		command := update.command(files)
		if older > 0 {
			writeOlder(w, older, command)
			continue
		}
		when := ";"
		if elsewhere > 0 {
			if elsewhere < n {
				them = "some of them"
			}
			when = fmt.Sprintf(" in this build, but another one can still have %s, such as with %s; if your change is why %s %s gone, or golyze checks only this build,", them, buildSetting(other.Env, other.Tags), they, are)
		}
		fmt.Fprintf(w, "%s %s gone%s run: %s\n", count(n, "recorded finding"), are, when, command)
	}
}

// writeOlder says how many findings are in entries that allow nothing, and what command
// records them.
func writeOlder(w io.Writer, n int, command escape.Command) {
	are := "are"
	if n == 1 {
		are = "is"
	}
	fmt.Fprintf(w, "%s %s recorded without a file, as an older golyze did; run: %s\n", count(n, "finding"), are, command)
}

// coversRecord reports whether a run with these targets lints a whole module that has
// a record.
func coversRecord(o engine.Options, targets []string) bool {
	_, modules := changed.Workspace(o.Dir)
	if module, err := baseline.ModuleRoot(o.Dir); err == nil {
		modules = append(modules, module)
	}
	modules = slices.DeleteFunc(modules, func(module string) bool { return !config.Exists(baseline.Path(module)) })
	if len(modules) == 0 {
		return false
	}
	o.Patterns = targets
	// The run says what is wrong with the targets.
	named, err := engine.ResolveTargets(o)
	return err == nil && slices.ContainsFunc(modules, named.CoversAllOf)
}

// openForBase finds the code before the change for the record. A repository without a
// remote has no default branch that the change started from, so that is the last
// commit.
func openForBase(dir, rev string) (*changed.Repo, changed.Reference, error) {
	repo, err := changed.OpenForBase(dir)
	if err != nil {
		return nil, changed.Reference{}, err
	}
	// The branch that a commit is picked for has numbers of its own.
	picking := false
	if rev == "" {
		if picking, err = repo.CherryPicking(); err != nil {
			return nil, changed.Reference{}, err
		}
	}
	if picking {
		rev = "HEAD"
	}
	ref, err := repo.Reference(rev)
	if errors.Is(err, changed.ErrNoRemote) && repo.IsRevision("HEAD") {
		ref, err = repo.Reference("HEAD")
	}
	return repo, ref, err
}
