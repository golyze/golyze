package cli

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/pathname"
	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/report"
)

// runChanged lints the working tree and the state before the change, both
// whole and with the current configuration, and compares them. The targets
// only choose what is reported, so that code moved into them is known. Findings
// at shadow decide neither whether it compares nor whether it fails, and without
// listShadow they can be missing.
func runChanged(o engine.Options, since newFlag, listShadow bool) (compared *comparison, err error) {
	if since.empty {
		return nil, &changed.ReferenceError{Msg: "--new= needs a revision after the ="}
	}
	dir, err := filepath.EvalSymlinks(o.Dir)
	if err != nil {
		return nil, err
	}
	open := func() (*changed.Repo, changed.Reference, error) {
		repo, err := changed.Open(dir)
		if err != nil {
			return nil, changed.Reference{}, err
		}
		ref, err := repo.Reference(since.rev)
		return repo, ref, err
	}
	if since.base {
		open = func() (*changed.Repo, changed.Reference, error) { return openForBase(dir, since.rev) }
	}
	repo, ref, err := open()
	if err != nil {
		return nil, err
	}
	defer func() {
		if e, ok := errors.AsType[*engine.ConfigError](err); ok && !since.base {
			if base := baseForConflict(dir, since.rev, repo, ref); base != "" {
				baseline.ResolveWith(e.Err, base)
			}
		}
	}()
	r := &changedRun{since: since, dir: dir, spell: spelling(o.Dir, dir), warn: &warnings{w: o.Warn, reference: ref.Name, seen: map[string]bool{}}, repo: repo, ref: ref, c: &comparison{reference: ref, repo: repo}}
	o.Warn = r.warn
	r.o = o
	// Also on the returns that find nothing to compare.
	defer func() {
		if compared != nil {
			compared.added, compared.existing = report.OnlyRules(compared.added, o.Rules), report.OnlyRules(compared.existing, o.Rules)
		}
	}()
	if err := r.lintNow(); err != nil {
		return nil, err
	}
	if err := r.narrow(wholeModule(dir, o.Patterns)); err != nil {
		return nil, err
	}
	load := baseline.Load
	if since.load != nil {
		load = since.load
	}
	if r.records, err = newChangedBaseline(r.now, load); err != nil {
		return nil, err
	}
	r.findDiff = sync.OnceValues(func() (*changed.Diff, error) { return repo.Diff(ref) })
	if r.diff, err = r.findDiff(); err != nil {
		return nil, err
	}
	defer func() {
		if r.weaker != nil {
			r.weaker.close()
		}
	}()
	if err := r.describe(); err != nil {
		return nil, err
	}
	reported, shadow := r.toCompare()
	switch {
	case len(reported) > 0:
		err = r.compare()
	case len(shadow) > 0 && listShadow:
		without := *r.c
		without.unknown = shadow
		if err := r.compare(); err != nil {
			without.before = []string{"the findings at shadow are not compared: " + err.Error()}
			return &without, nil
		}
	}
	if err != nil {
		return nil, err
	}
	return r.c, nil
}

// changedRun compares the working tree with the state before a change, for runChanged.
type changedRun struct {
	o     engine.Options // of the run on the working tree
	since newFlag
	dir   string // without links
	spell func(string) string
	warn  *warnings

	repo *changed.Repo
	// ref is what the change is compared with, and findDiff what differs from it.
	ref      changed.Reference
	diff     *changed.Diff
	findDiff func() (*changed.Diff, error)

	targets *engine.Targets
	modules *moduleSet
	// patterns are the packages of modules, and those that the targets add.
	patterns []string
	now      *engine.Result        // of the working tree
	covered  map[report.Issue]bool // the findings of now that the targets and rules cover

	records *changedBaseline
	renamed *renamedRules
	weaker  *weakerChange
	text    func(name string, data []byte) []byte // of a file before, as with the new names of rules
	edits   func() (*changed.Edits, error)
	// fork is where the change started if it lacks commits of ref, or nil.
	fork func() (*forkPoint, error)

	c *comparison
}

// lintNow lints the working tree: the modules whole, and the targets beyond them.
func (r *changedRun) lintNow() error {
	own, err := moduleOf(r.repo, r.dir)
	if err != nil {
		return err
	}
	targets, err := engine.ResolveTargets(r.o)
	if err != nil {
		return err
	}
	r.targets, r.modules = targets, newModuleSet(r.repo, r.dir, r.o.Patterns, targets.Patterns(), own)
	r.o.Compare, r.o.Within = true, targets
	pattern := func(m string) string { return below(r.dir, cmp.Or(m, r.dir)) }
	for _, m := range r.modules.all {
		r.patterns = append(r.patterns, pattern(m))
	}
	now, patterns, err := lintWhole(r.o, r.patterns, targets.Patterns())
	if err != nil {
		return err
	}
	for _, p := range targets.Patterns() {
		if !slices.Contains(r.patterns, p) {
			r.patterns = append(r.patterns, p)
		}
	}
	linted := slices.DeleteFunc(slices.Clone(r.modules.all), func(m string) bool { return !slices.Contains(patterns, pattern(m)) })
	r.o.Patterns = patterns
	targets.Tags = now.Tags
	// Before anything reads the findings, as baseline update does without
	// asking the targets.
	var cannot error
	now.Issues = slices.DeleteFunc(now.Issues, func(is report.Issue) bool {
		if is.ReportedIn == "" {
			return false
		}
		ok, err := targets.Covers(is)
		cannot = cmp.Or(cannot, err)
		return !ok
	})
	if cannot != nil {
		return cannot
	}
	r.now, r.c.now, r.c.options = now, now, r.o
	r.c.whole = func(module string) bool {
		m := pathname.Real(module)
		if slices.Contains(linted, m) || targets.CoversAllOf(m) {
			return true
		}
		// Without a module of its own, dir has those below it.
		return slices.Contains(linted, "") && pathname.Within(r.dir, m)
	}
	return nil
}

// narrow takes from the run what the targets cover. scope has those that say what else there is to
// lint.
func (r *changedRun) narrow(scope []string) error {
	now, targets := r.now, r.targets
	r.c.unlinted, r.c.targets = targets.Unlinted(), now.Kept
	shown := &r.c.targets
	shown.Checked, shown.ModuleDirs, shown.Unanalyzed, shown.Safe = 0, nil, nil, 0
	for module, dirs := range now.Packages {
		seen := map[string]bool{}
		for _, d := range dirs {
			ok, err := targets.Checks(d, now.Excluded)
			if err != nil {
				return err
			}
			if ok && !seen[d] {
				seen[d] = true
				shown.Checked++
			}
		}
		if len(seen) > 0 {
			shown.ModuleDirs = append(shown.ModuleDirs, module)
		}
	}
	shown.NotLinted = targets.NotLinted(scope, shown.ModuleDirs)
	for _, f := range now.Unanalyzed {
		ok, err := targets.CoversFile(f)
		if err != nil {
			return err
		}
		if ok {
			shown.Unanalyzed = append(shown.Unanalyzed, r.spell(f))
		}
	}
	shown.ModuleConfigs, shown.Packages, shown.NotNeeded = map[string][]string{}, map[string][]string{}, nil
	for _, m := range shown.ModuleDirs {
		shown.ModuleConfigs[m], shown.Packages[m] = now.ModuleConfigs[m], now.Packages[m]
	}
	for _, n := range now.NotNeeded {
		ok, err := targets.CoversModule(n.GoMod)
		if err != nil {
			return err
		}
		if ok {
			shown.NotNeeded = append(shown.NotNeeded, n)
		}
	}
	r.covered = map[report.Issue]bool{}
	for _, is := range report.OnlyRules(now.Issues, r.o.Rules) {
		ok, err := targets.Covers(is)
		if err != nil {
			return err
		}
		if ok {
			r.covered[is] = true
		}
	}
	return nil
}

// toCompare returns the directories with findings to compare, and those with findings at
// shadow, sorted.
func (r *changedRun) toCompare() (reported, shadow []string) {
	add := func(level, file string) {
		if level == config.Shadow.String() {
			shadow = append(shadow, filepath.Dir(file))
		} else {
			reported = append(reported, filepath.Dir(file))
		}
	}
	for is := range r.covered {
		add(is.Level, is.Pos.Filename)
	}
	slices.Sort(shadow)
	return reported, slices.Compact(shadow)
}

// describe sets what c says of the change without the findings of the state before.
func (r *changedRun) describe() error {
	c, repo, now, targets, diff := r.c, r.repo, r.now, r.targets, r.diff
	shown := &c.targets
	// The diff has only Go files, assembly and go.mod, and most changes are to
	// one of them.
	c.diff, c.unchanged = diff, diff.Empty() && repo.Unchanged(c.reference)
	shown.NotLinted.ChangedModules = changedModules(repo, diff, shown.NotLinted.OtherModules)
	var err error
	r.renamed, err = r.records.renamedSince(r.o, repo, c.reference, diff)
	if err != nil {
		return err
	}
	r.weaker = &weakerChange{o: r.o, repo: repo, ref: c.reference, diff: diff, b: r.records, renamed: r.renamed, moduleBefore: moduleBefore(repo, c.reference, r.findDiff), lowered: map[string]map[string]string{}, modBefore: map[string]bool{}}
	if c.weaker, err = r.weaker.find(); err != nil {
		fmt.Fprintf(r.warn, "golyze: cannot tell what makes golyze check less than at %s: %s\n", c.reference.Name, escape.Text(err.Error()))
	}
	// Such a rule is not out of date, and the list has the change.
	shown.NotNeeded = slices.DeleteFunc(shown.NotNeeded, func(n report.NotNeeded) bool {
		before, lowered := r.weaker.lowered[n.GoMod][n.Module]
		return lowered && premise.HoldsFor(n.Premise, n.Module, before)
	})
	for i := range c.weaker {
		c.weaker[i].Pos.Filename = r.spell(c.weaker[i].Pos.Filename)
	}
	r.text = r.renamed.text(repo, c.reference, diff)
	if c.recorded, err = r.records.grown(repo, c.reference, r.weaker.moduleBefore, r.renamed, shown.ModuleDirs, r.o.Rules); err != nil {
		return err
	}
	r.edits = sync.OnceValues(func() (*changed.Edits, error) {
		edits, err := repo.Edits(c.reference, diff, r.text)
		if err == nil {
			edits.Renames = r.renamed.byModule
		}
		return edits, err
	})
	if r.since.base || len(now.OfBaseline.Fewer) > 0 {
		if c.edits, err = r.edits(); err != nil {
			return err
		}
	}
	if r.since.base {
		if err := r.records.resolve(c.reference, c.edits); err != nil {
			return err
		}
	}
	if err := c.changedFiles(repo, r.text, r.dir, now.Tags, targets, r.findDiff, r.modules.of, now.Linted); err != nil {
		return err
	}
	for i, f := range c.notChecked {
		c.notChecked[i] = r.spell(f)
	}
	// Without REV, the reference is the merge base.
	r.fork = sync.OnceValues(func() (*forkPoint, error) {
		if r.since.base || r.since.rev == "" {
			return nil, nil
		}
		return findFork(r.o, repo, diff, r.records)
	})
	if len(c.weaker)+len(c.recorded)+len(c.suppressions) > 0 {
		if c.fork, err = r.fork(); err == nil && c.fork != nil {
			err = c.fork.ownLines(c, r.o, r.records, r.spell)
		}
		if err != nil {
			return err
		}
	}
	for i, s := range c.suppressions {
		c.suppressions[i].File = r.spell(s.File)
	}
	return nil
}

// comparing compares the findings on the working tree with those before the change.
type comparing struct {
	*changedRun

	// then are the options of the run on the state before, which is in tree. places says
	// where its files and rules are now, and moved where dir was.
	then   engine.Options
	tree   *changed.Tree
	places *changed.Places
	moved  move
	// moduleBefore returns the directory that a module had.
	moduleBefore func(module string) (string, error)
	before       *findings
	// raised and into are what the change did to the conditions of the build. asBuilt are
	// the findings of before without it, and failed the rules that failed then.
	raised  *raisedGo
	into    *intoBuild
	asBuilt []report.Issue
	failed  []string

	added, existing []report.Issue
	// unanalyzed are the packages of which cgo failed, which are in neither.
	unanalyzed []report.Issue
	// untyped are the files, by their name in the repository, whose package did not
	// type-check before.
	untyped map[string]bool
	// back are the entries of the baseline that the change brings back, by finding.
	back map[report.Issue]*changed.Origin
}

// compare sets what c says of the findings.
func (r *changedRun) compare() error {
	p, err := r.lintThen()
	if err != nil {
		return err
	}
	defer p.tree.Close()
	if err := p.match(); err != nil {
		return err
	}
	if err := p.leaveOutUntyped(); err != nil {
		return err
	}
	// These are often about the machine, so the reference has them too. The
	// packages would stay unchecked in every run without a word.
	p.unanalyzed = slices.DeleteFunc(slices.Clone(p.now.Issues), func(is report.Issue) bool { return !is.CgoFailed })
	p.added = slices.DeleteFunc(p.added, func(is report.Issue) bool { return is.CgoFailed })
	p.existing = slices.DeleteFunc(p.existing, func(is report.Issue) bool { return is.CgoFailed })
	p.tellBefore()
	if !p.since.base {
		if err := p.explainExisting(); err != nil {
			return err
		}
	}
	return p.divide()
}

// lintThen lints the state before the change. The caller closes its tree.
func (r *changedRun) lintThen() (*comparing, error) {
	c, repo, now, diff := r.c, r.repo, r.now, r.diff
	p := &comparing{changedRun: r, then: r.o}
	then := &p.then
	then.Rules, then.Within = nil, nil // both are about the working tree
	then.Patterns = slices.Clone(r.patterns)
	for i, m := range r.modules.all {
		mv, err := findMove(repo, c.reference, r.findDiff, m)
		switch {
		case err != nil:
			return nil, err
		case m == r.modules.own:
			p.moved = mv // and dir with it
		default:
			// Not relative to dir, which can have been elsewhere.
			then.Patterns[i] = filepath.ToSlash(cmp.Or(mv.from, m)) + "/..."
		}
	}
	for i := len(r.modules.all); i < len(then.Patterns) && r.modules.own != ""; i++ {
		from, rest := splitPattern(r.dir, then.Patterns[i])
		if m, err := moduleOf(repo, from); err == nil && m != r.modules.own {
			then.Patterns[i] = filepath.ToSlash(from) + rest
		}
	}
	places, err := repo.PlacesNow(c.reference, diff)
	if err != nil {
		return nil, err
	}
	places.OldIDs = r.renamed.byConfig
	p.places, p.moduleBefore = places, moduleBefore(repo, c.reference, r.findDiff)
	p.raised = &raisedGo{repo: repo, diff: diff, now: now, moduleBefore: p.moduleBefore}
	p.into = &intoBuild{diff: diff, now: now, read: now.Files, weaker: r.weaker}
	run := changed.Run{Dir: r.dir, Typed: r.o.Dir, Files: now.Files, Headers: now.Headers, Workspace: r.modules.own == "" || len(r.modules.all) > 1, Diff: r.findDiff}
	lint := func(without []string) (*findings, *changed.Tree, error) {
		run.Without = without
		return lintBefore(p.then, places, repo, c.reference, run, p.moved, conditions{p.raised, p.into}, r.warn.before)
	}
	before, tree, err := lint(nil)
	if err == nil {
		if before, err = withoutBreaking(before, tree, lint); err != nil {
			tree.Close()
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot lint the code at %s: %w", c.reference.Name, err)
	}
	c.before = before.Errors
	if before.OldGo != nil {
		// What fails only on the code as it was leaves its number of findings unknown.
		for _, e := range before.OldGo.Errors {
			if !slices.Contains(c.before, e) {
				c.before = append(c.before, e)
			}
		}
		before = before.withoutConditionsWhereTheyBreak().withOldWhereImportsBreak()
	}
	p.before, p.tree = before, tree
	return p, nil
}

// pair divides the findings now by whether before has them. before has to have the
// suppressed ones too, or those of now would stand for others.
func (p *comparing) pair(now, before []report.Issue) (added, existing []report.Issue, err error) {
	return changed.Match(p.diff, p.c.edits, p.tree, slices.Concat(now, p.now.Suppressed), before, p.c.unchecked, p.text)
}

// toShow returns those of the findings that the targets and rules cover.
func (p *comparing) toShow(issues []report.Issue) []report.Issue {
	return report.Finish(slices.DeleteFunc(issues, func(is report.Issue) bool { return !p.covered[is] }))
}

// match divides the findings, and tells which old ones show since the change without
// being of it.
func (p *comparing) match() error {
	c, now := p.c, p.now
	typesOnly := func(is report.Issue) bool { return p.tree.TypesOnly(is.Pos.Filename) }
	p.before.Issues = slices.DeleteFunc(p.before.Issues, typesOnly)
	var err error
	if c.edits, err = p.edits(); err != nil {
		return err
	}
	c.edits.Checked = p.before.checked(p.tree)
	c.unchecked = append(c.unchecked, p.leftUnchecked()...)
	if p.added, p.existing, err = p.pair(now.Issues, p.before.Issues); err != nil {
		return err
	}
	asBuilt, fewer := p.into.shownBefore(p.before, p.tree)
	p.asBuilt = slices.DeleteFunc(asBuilt, typesOnly)
	if p.before.OldGo != nil {
		p.failed = p.before.OldGo.Failed
	}
	if fewer {
		// Of the old findings alone, so that a new one cannot take the place of one.
		only, _, err := p.pair(p.existing, p.asBuilt)
		if err != nil {
			return err
		}
		only = slices.DeleteFunc(only, func(is report.Issue) bool { return !p.covered[is] })
		only = p.records.unrecorded(only, p.existing)
		c.intoBuild, only = p.into.shows(p.repo, only, p.raised, p.failed)
		for _, b := range c.intoBuild {
			for i, f := range b.Files {
				b.Files[i] = p.spell(f)
			}
		}
		c.raisedGo = p.raised.shows(only, p.failed)
		for _, g := range c.raisedGo {
			g.Pos.Filename = p.spell(g.Pos.Filename)
		}
	}
	c.compared, c.everyAdded = true, slices.Clone(p.added)
	return nil
}

// leftUnchecked returns the files with old findings that the change left alone and whose
// directory the run no longer lints, as below a go.mod that the change added.
func (p *comparing) leftUnchecked() []string {
	linted, changes := map[string]bool{}, map[string]bool{}
	for _, d := range p.now.Linted {
		if name, ok := p.repo.Rel(filepath.Join(d, "go.mod")); ok {
			linted[path.Dir(name)] = true
		}
	}
	for _, name := range slices.Concat(p.diff.Changed(), p.diff.Removed()) {
		changes[name] = true
	}
	var out []string
	for _, file := range filesOf(p.before.Issues) {
		if name, ok := p.repo.Rel(p.tree.Original(file)); ok && !changes[name] && !linted[path.Dir(name)] {
			out = append(out, name)
		}
	}
	return out
}

// leaveOutUntyped takes from added what the state before cannot be asked about.
func (p *comparing) leaveOutUntyped() error {
	c, repo := p.c, p.repo
	unread := map[string]bool{}
	for _, m := range p.tree.Now(p.diff, unparsed(p.before.Untyped, p.added)) {
		unread[m.File] = true
	}
	p.untyped = map[string]bool{}
	for _, m := range p.tree.Now(p.diff, p.before.Untyped) {
		p.untyped[m.File] = true
		file := filepath.Join(repo.Root, filepath.FromSlash(m.File))
		ok, err := p.targets.CoversFile(file)
		if err == nil && !ok {
			// A named file is not checked either when its package fails.
			ok, err = p.targets.CoversPackage(filepath.Dir(file))
		}
		if err != nil {
			return err
		}
		if ok {
			c.notCompared = append(c.notCompared, p.spell(filepath.Join(repo.Root, filepath.FromSlash(m.Dir))))
		}
	}
	slices.Sort(c.notCompared)
	c.notCompared = slices.Compact(c.notCompared)
	p.added = slices.DeleteFunc(p.added, func(is report.Issue) bool {
		name, ok := repo.Rel(is.Pos.Filename)
		drop := ok && p.untyped[name] && (is.Rule != linters.ForeignSuppression || unread[name])
		if drop {
			c.untold = append(c.untold, is)
		}
		return drop
	})
	return nil
}

// tellBefore sets what c can be asked about the state before.
func (p *comparing) tellBefore() {
	c, repo := p.c, p.repo
	old := sync.OnceValue(func() map[string]map[baseline.Entry]bool {
		out := map[string]map[baseline.Entry]bool{}
		for module, entries := range (&engine.Result{Kept: engine.Kept{Issues: p.before.Issues, ModuleDirs: p.before.ModuleDirs}}).Entries() {
			out[module] = map[baseline.Entry]bool{}
			for e := range entries {
				out[module][e.Anywhere()] = true
			}
		}
		return out
	})
	c.had = func(module string, e baseline.Entry) (bool, error) {
		from, err := p.moduleBefore(module)
		return old()[p.tree.PathForGo(from)][e], err
	}
	p.back = p.records.broughtBack(repo, c.reference, p.added, c.edits, p.warn)
	for _, is := range p.added {
		if p.back[is] == nil && c.edits.Wrote(is) {
			c.wrote = append(c.wrote, is)
		}
	}
	c.ignoredByHand = func(files []string) ([]changed.Ignored, error) {
		ignored, err := p.tree.Ignored(files)
		for i, f := range ignored {
			ignored[i].Source = p.spell(f.Source)
		}
		return slices.DeleteFunc(ignored, func(i changed.Ignored) bool { return saysGenerated(i.Path) }), err
	}
}

// explainExisting leaves out the findings in files that git ignores, and finds those that
// golyze run reports only since the change.
func (p *comparing) explainExisting() error {
	c := p.c
	var err error
	c.ignored, p.existing, err = splitIgnored(c.ignoredByHand, p.records, p.existing, func(is report.Issue) bool { return p.covered[is] })
	if err != nil {
		return err
	}
	for i, f := range c.ignored {
		c.ignored[i].Path = p.spell(f.Path)
	}
	was := *p.before
	was.Issues, was.Failed = p.asBuilt, union(p.before.Failed, p.failed)
	u := &nowUnrecorded{c: c, records: p.records, weaker: p.weaker, covered: p.covered, was: &was, tree: treeRun{o: p.then, places: p.places, tree: p.tree, was: p.moved.before(p.dir)}, match: p.pair}
	if c.unrecorded, err = u.find(p.existing); err != nil {
		fmt.Fprintf(p.warn, "golyze: cannot tell which old findings golyze run reports only since %s: %s\n", c.reference.Name, escape.Text(p.tree.Original(err.Error())))
	}
	return nil
}

// divide takes the findings that the baseline has from added, and sets those of c.
func (p *comparing) divide() error {
	c := p.c
	news := report.OnlyRules(p.toShow(slices.Clone(p.added)), p.o.Rules)
	if len(news) > 0 {
		var err error
		if c.fork, err = p.fork(); err == nil && c.fork != nil {
			news, err = c.fork.ownFindings(c.edits, news, p.back)
		}
		if err != nil {
			return err
		}
	}
	c.broughtBack = describeBroughtBack(news, p.back)
	added, recorded := p.records.divide(p.added, c.edits, p.back)
	p.existing = append(p.existing, recorded...)
	p.added = append(added, p.unanalyzed...)
	c.added, c.existing = append(c.added, p.toShow(p.added)...), p.toShow(p.existing)
	report.Sort(c.added)
	offered := map[report.Issue]bool{}
	for _, is := range p.added {
		offered[is] = p.covered[is]
	}
	known := slices.DeleteFunc(slices.Clone(p.now.Issues), func(is report.Issue) bool { return offered[is] })
	c.stillAdded = func(edits map[string]changed.Edit, now []report.Issue) ([]report.Issue, error) {
		var out []report.Issue
		for _, is := range report.OnlyRules(changed.Unknown(edits, now, known), p.o.Rules) {
			if name, ok := p.repo.Rel(is.Pos.Filename); ok && p.untyped[name] && !is.CgoFailed {
				continue
			}
			ok, err := p.targets.Covers(is)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, is)
			}
		}
		out = report.Finish(out)
		return out, p.targets.KeepFixes(out)
	}
	return p.targets.KeepFixes(c.added)
}
