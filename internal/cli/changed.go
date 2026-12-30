package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/premise"
	"github.com/golyze/golyze/internal/report"
)

// newFlag is --new or --new=REV.
type newFlag struct {
	set bool
	rev string
	// empty: a value was given, and it has nothing in it, as when a script
	// passes a variable that is not set.
	empty bool
	// next is the argument after a bare --new, a target that may have been
	// meant as the revision.
	next string
	// base: it is --base of a command about the baseline.
	base bool
	// load reads the record of a module in place of baseline.Load. It can be in
	// conflict with base.
	load func(module string) (*baseline.Record, error)
}

func (f *newFlag) followedBy(arg string) { f.next = arg }

// checkNext rejects a target after --new that names a revision, which would
// otherwise be linted, or fail as a package that does not exist.
func (f *newFlag) checkNext(dir string) error {
	if f.next == "" {
		return nil
	}
	repo, err := changed.Open(dir)
	// Without a repository, the run itself says why it cannot compare.
	if err != nil || !repo.IsRevision(f.next) {
		return nil
	}
	path := f.next
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	word := escape.Text(f.next)
	if _, err := os.Stat(path); err != nil {
		return &changed.ReferenceError{Msg: fmt.Sprintf("%s is a revision, not a target: write --new=%s to compare with it", word, word)}
	}
	// No revision starts with "./".
	return &changed.ReferenceError{Msg: fmt.Sprintf("%s is both a revision and a path: write --new=%s to compare with the revision, or ./%s to lint the path", word, word, word)}
}

func (f *newFlag) String() string   { return f.rev }
func (f *newFlag) IsBoolFlag() bool { return true }

func (f *newFlag) Set(s string) error {
	// The flag package passes "true" for a flag without a value.
	f.set, f.rev, f.empty = true, s, s == ""
	if s == "true" {
		f.rev = ""
	}
	return nil
}

// comparison is the result of a run that reports only what a change added.
type comparison struct {
	reference changed.Reference
	// unchanged means that no file differs from the reference.
	unchanged bool
	// added and existing divide the findings on the working tree.
	added, existing []report.Issue
	// before are the failures to analyze the state before the change, where
	// findings can be missing and so count as added.
	before []string
	// suppressions are the comments that the change added, notChecked the
	// changed files that the build leaves out, and notCompared the
	// directories of the packages that did not type-check before.
	// weaker is what the change did to make golyze check less.
	weaker []report.Weaker
	// raisedGo has the old findings that only a raised `go` line shows.
	raisedGo []*raisedLine
	// intoBuild has the old findings that only show since the change brought files into
	// the build.
	intoBuild []*broughtIn
	// unrecorded has the other old findings that golyze run reports only since the change.
	unrecorded              []*unrecordedLine
	suppressions            []changed.Suppression
	notChecked, notCompared []string
	// ignored are the hand-written files that git ignores, whose findings are in
	// neither added nor existing.
	ignored []ignoredFile
	// ignoredByHand returns those of some files with findings that are hand-written and
	// that git ignores. It is set with compared.
	ignoredByHand func(files []string) ([]changed.Ignored, error)
	// unchecked are the changed files that are generated, and those that the
	// build leaves out, also outside the targets, by their name in the repository.
	unchecked []string
	// unknown are the directories with findings at shadow of which golyze could
	// not tell whether the change added them.
	unknown []string
	// wrote are those of the findings that the change added, in any code of the
	// modules, that are in code that it wrote.
	wrote []report.Issue
	// untold are the findings left out of added since their package did not
	// type-check before, so golyze cannot tell whether the change wrote them.
	untold []report.Issue
	// unedited are those of added in code that the change did not edit. See findUnedited.
	unedited []uneditedCode
	// broughtBack are those of existing that the change brings back with their entries.
	broughtBack []report.BroughtBack
	// recorded are the rules of which the baseline has more findings than before.
	recorded []report.RuleCount
	// fork is set when the change lacks commits of the reference and golyze asked where it
	// started.
	fork *forkPoint
	// suppressionsSince returns the comments that were added since a revision.
	suppressionsSince func(ref changed.Reference, diff *changed.Diff, renamed func(name string, data []byte) []byte) ([]changed.Suppression, error)
	diff              *changed.Diff
	edits             *changed.Edits // set when the baseline is compared
	// targets is what the run on the working tree found, narrowed to the targets
	// in Checked, ModuleDirs, NotLinted, Unanalyzed and NotNeeded, to their
	// modules in ModuleConfigs and Packages, and by Options.Within in RuleLevels.
	// Safe is zeroed. The rest is the whole run's, but result replaces its
	// Issues.
	targets  engine.Kept
	unlinted []report.Unlinted
	// options are those of the run on the working tree, and stillAdded picks
	// from its findings after edits those that the change added.
	options    engine.Options
	stillAdded func(edits map[string]changed.Edit, now []report.Issue) ([]report.Issue, error)
	// now is the run on the working tree, and whole says whether it linted all of
	// a module. compared is false when nothing that the targets and rules cover
	// needed the state before, and everyAdded then lacks what the change added.
	// had says whether an entry of a module had findings before the change.
	now        *engine.Result
	compared   bool
	had        func(module string, e baseline.Entry) (bool, error)
	everyAdded []report.Issue
	repo       *changed.Repo
	whole      func(module string) bool
}

// result is what the change added, with c.targets for the rest of Kept. A field
// added to Kept comes from the whole run unless runChanged narrows it to the
// targets.
func (c *comparison) result() *engine.Result {
	kept := c.targets
	kept.Issues = c.added
	return &engine.Result{Kept: kept, Errors: c.now.Errors, Times: c.now.Times, Unlinted: c.unlinted}
}

const excludedReason = "excluded by its build constraints"

func (c *comparison) notComparedReason() string {
	return "does not type-check at " + c.reference.Name
}

// writeUnchanged says that the run could not have found anything new, as after
// a push to the default branch, whose merge base is the commit itself. A failure
// of cgo is new also then.
func (c *comparison) writeUnchanged(w io.Writer) {
	if c.unchanged && len(c.added) == 0 {
		file := "file"
		if len(c.ignored) > 0 {
			file = "other file"
		}
		fmt.Fprintf(w, "nothing to compare: no %s differs from %s; --new=REV compares with an earlier commit\n", file, c.reference.Name)
	}
}

// writeText writes what follows the added findings in the text format, before
// the outcome.
func (c *comparison) writeText(w io.Writer, rel func(string) string) {
	name := func(path string) string { return escape.Text(rel(path)) }
	for _, l := range c.weaker {
		fmt.Fprintf(w, "weaker: %s:%d: %s\n", name(l.Pos.Filename), l.Pos.Line, l.Text)
	}
	for _, r := range c.raisedGo {
		fmt.Fprintf(w, "%s:%d: %s\n", name(r.Pos.Filename), r.Pos.Line, escape.Text(r.Text))
	}
	writeIntoBuild(w, c.intoBuild, rel)
	writeUnrecorded(w, c.unrecorded)
	writeBroughtBack(w, c.broughtBack, rel)
	writeUnedited(w, c.unedited, rel)
	for _, s := range c.suppressions {
		fmt.Fprintf(w, "new suppression: %s:%d: %s\n", name(s.File), s.Line, escape.Text(strings.Join(strings.Fields(s.Text), " ")))
	}
	for _, f := range c.notChecked {
		fmt.Fprintf(w, "not checked: %s (%s)\n", name(f), excludedReason)
	}
	for _, d := range c.notCompared {
		fmt.Fprintf(w, "not compared: %s (%s)\n", name(d), c.notComparedReason())
	}
	writeIgnoredFiles(w, c.ignored, rel)
	for _, r := range c.recorded {
		fmt.Fprintf(w, "recorded: %s: %d more existing %s\n", escape.Text(r.Rule), r.Count, strings.TrimPrefix(count(r.Count, "finding"), strconv.Itoa(r.Count)+" "))
	}
	c.writeBehind(w, rel)
	c.writeUnchanged(w)
}

// counted is the number of findings that are not only recorded.
func counted(issues []report.Issue) int {
	n := 0
	for _, is := range issues {
		if is.Level != "shadow" {
			n++
		}
	}
	return n
}

// changes is what the json format says beside the added findings.
func (c *comparison) changes(rel func(string) string) *report.Changes {
	out := &report.Changes{
		Existing:        counted(c.existing),
		Weaker:          c.weaker,
		Recorded:        c.recorded,
		Behind:          c.behind(),
		BroughtBack:     c.broughtBack,
		NewSuppressions: []report.Suppression{},
		NotChecked:      []report.NotChecked{},
		NotCompared:     []report.NotCompared{},
	}
	out.Reference.Commit, out.Reference.Name = c.reference.Commit, c.reference.Name
	for _, r := range c.raisedGo {
		out.RaisedGo = append(out.RaisedGo, r.RaisedGo)
	}
	for _, b := range c.intoBuild {
		out.IntoBuild = append(out.IntoBuild, b.IntoBuild)
	}
	for _, l := range c.unrecorded {
		out.Unrecorded = append(out.Unrecorded, l.Unrecorded)
	}
	for _, u := range c.unedited {
		out.Unedited = append(out.Unedited, u.Unedited)
	}
	for _, s := range c.suppressions {
		out.NewSuppressions = append(out.NewSuppressions, report.Suppression{Text: s.Text, Pos: report.Position{Filename: s.File, Line: s.Line, Column: s.Column}})
	}
	for _, f := range c.notChecked {
		out.NotChecked = append(out.NotChecked, report.NotChecked{Filename: f, Reason: excludedReason})
	}
	for _, d := range c.notCompared {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: d, Reason: c.notComparedReason()})
	}
	for _, f := range c.ignored {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: filepath.Dir(f.Path), Filename: f.Path, Reason: f.reason(rel)})
	}
	for _, d := range c.unknown {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: d, Reason: "cannot be linted at " + c.reference.Name})
	}
	return out
}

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
			if base, _, _ := baseToRecord(dir, since.rev, repo, ref); base != "" {
				baseline.ResolveWith(e.Err, shellArg(base))
			}
		}
	}()
	c := &comparison{reference: ref}
	warn := &warnings{w: o.Warn, reference: c.reference.Name, seen: map[string]bool{}}
	o.Warn = warn
	// Also on the returns that find nothing to compare.
	defer func() {
		if compared != nil {
			compared.added, compared.existing = report.OnlyRules(compared.added, o.Rules), report.OnlyRules(compared.existing, o.Rules)
		}
	}()
	module, err := moduleOf(repo, dir)
	if err != nil {
		return nil, err
	}
	targets, err := engine.ResolveTargets(o)
	if err != nil {
		return nil, err
	}
	workspace, ok := repo.Workspace(dir)
	inWorkspace := func(module string) bool {
		rel, inRepo := repo.Rel(module)
		return inRepo && slices.Contains(workspace, filepath.Join(repo.Root, rel))
	}
	if ok && !inWorkspace(module) {
		module = "" // go lints none that the workspace leaves out
	}
	modules := []string{module}
	if module == "" && len(o.Patterns) > 0 {
		modules = workspace
	} else if module != "" {
		// A target can be in another module than dir.
		for _, p := range targets.Patterns() {
			from, _ := splitPattern(dir, p)
			m, err := moduleOf(repo, from)
			if err == nil && inWorkspace(m) && !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
		}
	}
	scope := wholeModule(dir, o.Patterns)
	o.Compare, o.Patterns = true, nil
	for _, m := range modules {
		o.Patterns = append(o.Patterns, below(dir, cmp.Or(m, dir)))
	}
	for _, p := range targets.Patterns() {
		if !slices.Contains(o.Patterns, p) {
			o.Patterns = append(o.Patterns, p)
		}
	}
	whole, wholeModules := slices.Clone(o.Patterns), modules
	o.Within = targets
	now, err := engine.Run(o)
	for module == "" || len(modules) > 1 {
		// A module of the workspace can have no packages for this build.
		var ue *engine.UsageError
		if !errors.As(err, &ue) {
			break
		}
		n := len(o.Patterns)
		for i := range slices.Backward(modules) {
			if p := o.Patterns[i]; names(ue.Patterns, p) && !names(targets.Patterns(), p) {
				o.Patterns, modules = slices.Delete(o.Patterns, i, i+1), slices.Delete(slices.Clone(modules), i, i+1)
			}
		}
		if len(o.Patterns) == n || n == 0 {
			break
		}
		now, err = engine.Run(o)
	}
	if err != nil {
		return nil, err
	}
	targets.Tags, c.options = now.Tags, o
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
		return nil, cannot
	}
	c.now, c.repo, c.targets = now, repo, now.Kept
	shown := &c.targets
	linted := modules
	c.whole = func(module string) bool {
		m := real(module)
		if slices.Contains(linted, m) {
			return true
		}
		// Without a module of its own, dir has those below it.
		rel, err := filepath.Rel(dir, m)
		return slices.Contains(linted, "") && err == nil && filepath.IsLocal(rel)
	}
	c.unlinted = targets.Unlinted()
	shown.Checked, shown.ModuleDirs, shown.Unanalyzed, shown.Safe = 0, nil, nil, 0
	for module, dirs := range now.Packages {
		seen := map[string]bool{}
		for _, d := range dirs {
			ok, err := targets.Checks(d, now.Excluded)
			if err != nil {
				return nil, err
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
	spell := spelling(o.Dir, dir)
	for _, f := range now.Unanalyzed {
		ok, err := targets.CoversFile(f)
		if err != nil {
			return nil, err
		}
		if ok {
			shown.Unanalyzed = append(shown.Unanalyzed, spell(f))
		}
	}
	shown.ModuleConfigs, shown.Packages, shown.NotNeeded = map[string][]string{}, map[string][]string{}, nil
	for _, m := range shown.ModuleDirs {
		shown.ModuleConfigs[m], shown.Packages[m] = now.ModuleConfigs[m], now.Packages[m]
	}
	for _, n := range now.NotNeeded {
		ok, err := targets.CoversModule(n.GoMod)
		if err != nil {
			return nil, err
		}
		if ok {
			shown.NotNeeded = append(shown.NotNeeded, n)
		}
	}
	load := baseline.Load
	if since.load != nil {
		load = since.load
	}
	records, err := newChangedBaseline(now, load)
	if err != nil {
		return nil, err
	}
	covered := map[report.Issue]bool{}
	for _, is := range report.OnlyRules(now.Issues, o.Rules) {
		ok, err := targets.Covers(is)
		if err != nil {
			return nil, err
		}
		if ok {
			covered[is] = true
		}
	}
	// The directories of what is there to compare, by whether it is at shadow.
	toCompare := map[bool][]string{}
	compares := func(level, file string) {
		shadow := level == config.Shadow.String()
		toCompare[shadow] = append(toCompare[shadow], filepath.Dir(file))
	}
	for is := range covered {
		compares(is.Level, is.Pos.Filename)
	}
	findDiff := sync.OnceValues(func() (*changed.Diff, error) { return repo.Diff(c.reference) })
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = findDiff() })
	defer wg.Wait()
	// Apart from the findings: a comment can hide all of them.
	moduleIn := func(file string) (string, bool) {
		m, err := moduleOf(repo, filepath.Dir(file))
		if err != nil || m == "" {
			return "", false
		}
		// By name in the repository: the case of the spellings can differ.
		name, _ := repo.Rel(m)
		if slices.ContainsFunc(wholeModules, func(w string) bool {
			n, ok := repo.Rel(w)
			return ok && n == name
		}) {
			return m, true
		}
		// An import path names a module of the workspace that the
		// directories to load do not, and the targets narrow the files.
		if ok && len(targets.Patterns()) > 0 && inWorkspace(m) {
			return m, true
		}
		// Above the modules of a workspace, the patterns are below dir.
		rel, err := filepath.Rel(dir, file)
		below := err == nil && filepath.IsLocal(rel)
		return m, below && slices.Contains(wholeModules, "") && (!ok || inWorkspace(m))
	}
	diff, err := findDiff()
	if err != nil {
		return nil, err
	}
	// The diff has only Go files, assembly and go.mod, and most changes are to
	// one of them.
	c.diff, c.unchanged = diff, diff.Empty() && repo.Unchanged(c.reference)
	shown.NotLinted.ChangedModules = changedModules(repo, diff, shown.NotLinted.OtherModules)
	renamed, err := records.renamedSince(o, repo, c.reference, diff)
	if err != nil {
		return nil, err
	}
	weaker := &weakerChange{o: o, repo: repo, ref: c.reference, diff: diff, b: records, renamed: renamed, moduleBefore: moduleBefore(repo, c.reference, findDiff), lowered: map[string]map[string]string{}, modBefore: map[string]bool{}}
	defer weaker.close()
	if c.weaker, err = weaker.find(); err != nil {
		fmt.Fprintf(warn, "golyze: cannot tell what makes golyze check less than at %s: %s\n", c.reference.Name, escape.Text(err.Error()))
	}
	// Such a rule is not out of date, and the list has the change.
	shown.NotNeeded = slices.DeleteFunc(shown.NotNeeded, func(n report.NotNeeded) bool {
		before, lowered := weaker.lowered[n.GoMod][n.Module]
		return lowered && premise.HoldsFor(n.Premise, n.Module, before)
	})
	for i := range c.weaker {
		c.weaker[i].Pos.Filename = spell(c.weaker[i].Pos.Filename)
	}
	text := renamed.text(repo, c.reference, diff)
	if c.recorded, err = records.grown(repo, c.reference, weaker.moduleBefore, renamed, shown.ModuleDirs, o.Rules); err != nil {
		return nil, err
	}
	edits := sync.OnceValues(func() (*changed.Edits, error) {
		edits, err := repo.Edits(c.reference, diff, text)
		if err == nil {
			edits.Renames = renamed.byModule
		}
		return edits, err
	})
	if since.base || len(now.OfBaseline.Fewer) > 0 {
		if c.edits, err = edits(); err != nil {
			return nil, err
		}
	}
	if since.base {
		if err := records.resolve(c.reference, c.edits); err != nil {
			return nil, err
		}
	}
	if err := c.changedFiles(repo, text, dir, now.Tags, targets, findDiff, moduleIn, now.Linted); err != nil {
		return nil, err
	}
	for i, f := range c.notChecked {
		c.notChecked[i] = spell(f)
	}
	// Without REV, the reference is the merge base.
	fork := sync.OnceValues(func() (*forkPoint, error) {
		if since.base || since.rev == "" {
			return nil, nil
		}
		return findFork(o, repo, c.reference, records)
	})
	if len(c.weaker)+len(c.recorded)+len(c.suppressions) > 0 {
		if c.fork, err = fork(); err == nil && c.fork != nil {
			err = c.fork.ownLines(c, o, records, spell)
		}
		if err != nil {
			return nil, err
		}
	}
	for i, s := range c.suppressions {
		c.suppressions[i].File = spell(s.File)
	}
	if len(toCompare[false]) == 0 {
		if len(toCompare[true]) == 0 || !listShadow {
			return c, nil
		}
		without := *c
		slices.Sort(toCompare[true])
		without.unknown = slices.Compact(toCompare[true])
		defer func() {
			if err != nil {
				without.before = []string{"the findings at shadow are not compared: " + err.Error()}
				compared, err = &without, nil
			}
		}()
	}
	then, moved := o, move{}
	then.Rules, then.Within = nil, nil // both are about the working tree
	then.Patterns = whole
	for i, m := range wholeModules {
		mv, err := findMove(repo, c.reference, findDiff, m)
		switch {
		case err != nil:
			return nil, err
		case m == module:
			moved = mv // and dir with it
		default:
			// Not relative to dir, which can have been elsewhere.
			then.Patterns[i] = filepath.ToSlash(cmp.Or(mv.from, m)) + "/..."
		}
	}
	for i := len(wholeModules); i < len(then.Patterns) && module != ""; i++ {
		from, rest := splitPattern(dir, then.Patterns[i])
		if m, err := moduleOf(repo, from); err == nil && m != module {
			then.Patterns[i] = filepath.ToSlash(from) + rest
		}
	}
	places, err := repo.PlacesNow(c.reference, diff)
	if err != nil {
		return nil, err
	}
	places.OldIDs = renamed.byConfig
	was := moduleBefore(repo, c.reference, findDiff)
	raised := &raisedGo{repo: repo, diff: diff, now: now, moduleBefore: was}
	into := &intoBuild{diff: diff, now: now, read: now.Files, weaker: weaker}
	run := changed.Run{Dir: dir, Typed: o.Dir, Files: now.Files, Headers: now.Headers, Workspace: module == "" || len(wholeModules) > 1, Diff: findDiff}
	lint := func(without []string) (*findings, *changed.Tree, error) {
		run.Without = without
		return lintBefore(then, places, repo, c.reference, run, moved, conditions{raised, into}, warn.before)
	}
	before, tree, err := lint(nil)
	if err == nil {
		defer tree.Close()
		before, err = withoutBreaking(before, tree, lint)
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
	typesOnly := func(is report.Issue) bool { return tree.TypesOnly(is.Pos.Filename) }
	before.Issues = slices.DeleteFunc(before.Issues, typesOnly)
	toShow := func(issues []report.Issue) []report.Issue {
		return report.Finish(slices.DeleteFunc(issues, func(is report.Issue) bool { return !covered[is] }))
	}
	if c.edits, err = edits(); err != nil {
		return nil, err
	}
	c.edits.Checked = before.checked(tree)
	match := func(now, before []report.Issue) (added, existing []report.Issue) {
		return changed.Match(diff, c.edits, tree, now, before, c.unchecked, text)
	}
	added, existing := match(now.Issues, before.Issues)
	asBuilt, fewer := into.shownBefore(before, tree)
	asBuilt = slices.DeleteFunc(asBuilt, typesOnly)
	var failed []string
	if before.OldGo != nil {
		failed = before.OldGo.Failed
	}
	if fewer {
		// Of the old findings alone, so that a new one cannot take the place of one.
		only, _ := match(existing, asBuilt)
		only = slices.DeleteFunc(only, func(is report.Issue) bool { return !covered[is] })
		only = records.unrecorded(only, existing)
		c.intoBuild, only = into.shows(repo, only, raised, failed)
		for _, b := range c.intoBuild {
			for i, f := range b.Files {
				b.Files[i] = spell(f)
			}
		}
		c.raisedGo = raised.shows(only, failed)
		for _, r := range c.raisedGo {
			r.Pos.Filename = spell(r.Pos.Filename)
		}
	}
	c.compared, c.everyAdded = true, slices.Clone(added)
	unread := map[string]bool{}
	for _, m := range tree.Now(diff, unparsed(before.Untyped, added)) {
		unread[m.File] = true
	}
	untyped := map[string]bool{}
	for _, m := range tree.Now(diff, before.Untyped) {
		untyped[m.File] = true
		file := filepath.Join(repo.Root, filepath.FromSlash(m.File))
		ok, err := targets.CoversFile(file)
		if err == nil && !ok {
			// A named file is not checked either when its package fails.
			ok, err = targets.CoversPackage(filepath.Dir(file))
		}
		if err != nil {
			return nil, err
		}
		if ok {
			c.notCompared = append(c.notCompared, spell(filepath.Join(repo.Root, filepath.FromSlash(m.Dir))))
		}
	}
	slices.Sort(c.notCompared)
	c.notCompared = slices.Compact(c.notCompared)
	added = slices.DeleteFunc(added, func(is report.Issue) bool {
		name, ok := repo.Rel(is.Pos.Filename)
		drop := ok && untyped[name] && (is.Rule != linters.ForeignSuppression || unread[name])
		if drop {
			c.untold = append(c.untold, is)
		}
		return drop
	})
	// These are often about the machine, so the reference has them too. The
	// packages would stay unchecked in every run without a word.
	unanalyzed := slices.DeleteFunc(slices.Clone(now.Issues), func(is report.Issue) bool { return !is.CgoFailed })
	added = slices.DeleteFunc(added, func(is report.Issue) bool { return is.CgoFailed })
	existing = slices.DeleteFunc(existing, func(is report.Issue) bool { return is.CgoFailed })
	old := sync.OnceValue(func() map[string]map[baseline.Entry]bool {
		out := map[string]map[baseline.Entry]bool{}
		for module, entries := range (&engine.Result{Kept: engine.Kept{Issues: before.Issues, ModuleDirs: before.ModuleDirs}}).Entries() {
			out[module] = map[baseline.Entry]bool{}
			for e := range entries {
				out[module][e.Anywhere()] = true
			}
		}
		return out
	})
	c.had = func(module string, e baseline.Entry) (bool, error) {
		from, err := was(module)
		return old()[tree.Path(from)][e], err
	}
	back := records.broughtBack(repo, c.reference, added, c.edits, warn)
	for _, is := range added {
		if back[is] == nil && c.edits.Wrote(is) {
			c.wrote = append(c.wrote, is)
		}
	}
	c.ignoredByHand = func(files []string) ([]changed.Ignored, error) {
		ignored, err := tree.Ignored(files)
		for i, f := range ignored {
			ignored[i].Source = spell(f.Source)
		}
		return slices.DeleteFunc(ignored, func(i changed.Ignored) bool { return saysGenerated(i.Path) }), err
	}
	if !since.base {
		c.ignored, existing, err = splitIgnored(c.ignoredByHand, records, existing, func(is report.Issue) bool { return covered[is] })
		if err != nil {
			return nil, err
		}
		for i, f := range c.ignored {
			c.ignored[i].Path = spell(f.Path)
		}
		was := *before
		was.Issues, was.Failed = asBuilt, union(before.Failed, failed)
		u := &nowUnrecorded{c: c, records: records, weaker: weaker, covered: covered, was: &was, tree: treeRun{o: then, places: places, tree: tree, was: moved.before(dir)}, match: match}
		if c.unrecorded, err = u.find(existing); err != nil {
			fmt.Fprintf(warn, "golyze: cannot tell which old findings golyze run reports only since %s: %s\n", c.reference.Name, escape.Text(tree.Original(err.Error())))
		}
	}
	news := report.OnlyRules(toShow(slices.Clone(added)), o.Rules)
	if len(news) > 0 {
		if c.fork, err = fork(); err == nil && c.fork != nil {
			news, err = c.fork.ownFindings(c.edits, news, back)
		}
		if err != nil {
			return nil, err
		}
	}
	c.broughtBack = describeBroughtBack(news, back)
	added, recorded := records.divide(added, c.edits, back)
	existing = append(existing, recorded...)
	added = append(added, unanalyzed...)
	c.added, c.existing = append(c.added, toShow(added)...), toShow(existing)
	report.Sort(c.added)
	offered := map[report.Issue]bool{}
	for _, is := range added {
		offered[is] = covered[is]
	}
	known := slices.DeleteFunc(slices.Clone(now.Issues), func(is report.Issue) bool { return offered[is] })
	c.stillAdded = func(edits map[string]changed.Edit, now []report.Issue) ([]report.Issue, error) {
		var out []report.Issue
		for _, is := range report.OnlyRules(changed.Unknown(edits, now, known), o.Rules) {
			if name, ok := repo.Rel(is.Pos.Filename); ok && untyped[name] && !is.CgoFailed {
				continue
			}
			ok, err := targets.Covers(is)
			if err != nil {
				return nil, err
			}
			if ok {
				out = append(out, is)
			}
		}
		out = report.Finish(out)
		return out, targets.KeepFixes(out)
	}
	if err := targets.KeepFixes(c.added); err != nil {
		return nil, err
	}
	return c, nil
}

// unparsed returns those of the files whose package did not parse. It is asked
// for the comments of other tools among the findings, which the engine reads
// without types, but not in such a package. A syntax error is not always a
// finding: one in a generated file is none.
func unparsed(files []string, found []report.Issue) []string {
	if !slices.ContainsFunc(found, func(is report.Issue) bool { return is.Rule == linters.ForeignSuppression }) {
		return nil
	}
	broken := map[string]bool{}
	for _, f := range files {
		if _, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ParseComments|parser.SkipObjectResolution); err != nil {
			broken[filepath.Dir(f)] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(files), func(f string) bool { return !broken[filepath.Dir(f)] })
}

// changedFiles finds the changed Go and assembly files that are generated or that the build
// leaves out, those of the latter that the targets cover, and the suppression
// comments added to any.
func (c *comparison) changedFiles(repo *changed.Repo, renamed func(name string, data []byte) []byte, dir string, tags []string, targets *engine.Targets, findDiff func() (*changed.Diff, error), moduleIn func(string) (string, bool), linted []string) error {
	diff, err := findDiff()
	if err != nil {
		return err
	}
	isLinted := map[string]bool{} // by the name of the directory
	for _, d := range linted {
		// Rel resolves the links above a file.
		if name, ok := repo.Rel(filepath.Join(d, "go.mod")); ok {
			isLinted[path.Dir(name)] = true
		}
	}
	// Spelled as dir is, which can differ from repo.Root in case.
	top := dir
	if name, ok := repo.Rel(dir); ok && name != "." {
		for range strings.SplitSeq(name, "/") {
			top = filepath.Dir(top)
		}
	}
	var all, lintable, files []string
	dirs := map[string][]string{} // the directories, by module
	generated := (&report.Processor{}).IsGenerated
	for _, name := range diff.Changed() {
		file := filepath.Join(top, filepath.FromSlash(name))
		if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(file, ".go") && !report.IsAssembly(file) {
			continue
		}
		if !report.IsAssembly(file) { // where no comment suppresses
			all = append(all, file)
		}
		// A run drops the findings of such a file, but its code is still there.
		// Lints is false for it, so the listing below does not add it again.
		if !report.IsAssembly(file) && generated(file) {
			c.unchecked = append(c.unchecked, name)
		}
		module, ok := moduleIn(file)
		if !ok || !targets.Lints(module, file, isLinted[path.Dir(name)]) {
			continue
		}
		lintable = append(lintable, file)
		if d := filepath.Dir(file); !slices.Contains(dirs[module], d) {
			dirs[module] = append(dirs[module], d)
		}
		if ok, err := targets.CoversFile(file); err != nil {
			return err
		} else if ok {
			files = append(files, file)
		}
	}
	for module, in := range dirs {
		var patterns []string
		for _, d := range in {
			rel, err := filepath.Rel(module, d)
			if err != nil {
				return err
			}
			patterns = append(patterns, "./"+filepath.ToSlash(rel))
		}
		for chunk := range slices.Chunk(patterns, 500) {
			excluded, err := load.Excluded(load.Options{Dir: module, Patterns: chunk, Tags: tags})
			if err != nil {
				return err
			}
			for _, f := range excluded {
				if name, ok := repo.Rel(f); ok && slices.Contains(lintable, f) {
					c.unchecked = append(c.unchecked, name)
				}
				if slices.Contains(files, f) {
					c.notChecked = append(c.notChecked, f)
				}
			}
		}
	}
	slices.Sort(c.notChecked)
	files = slices.DeleteFunc(files, report.IsAssembly)
	c.suppressionsSince = func(ref changed.Reference, diff *changed.Diff, renamed func(name string, data []byte) []byte) ([]changed.Suppression, error) {
		// Of a file that is as it was at ref, every comment would count as added.
		touched := map[string]bool{}
		for _, name := range diff.Changed() {
			touched[name] = true
		}
		since := slices.DeleteFunc(slices.Clone(all), func(file string) bool {
			name, ok := repo.Rel(file)
			return !ok || !touched[name]
		})
		return repo.NewSuppressions(ref, diff, since, files, renamed)
	}
	c.suppressions, err = c.suppressionsSince(c.reference, diff, renamed)
	return err
}

// spelling returns a function that spells a path below real, which has no
// symbolic links, as the directory that the run was started in does, so that
// it reads like the path of a finding.
func spelling(typed, real string) func(string) string {
	for typed != real && filepath.Base(typed) == filepath.Base(real) && filepath.Dir(typed) != typed {
		typed, real = filepath.Dir(typed), filepath.Dir(real)
	}
	return func(p string) string {
		if p == real {
			return typed
		}
		if rest, ok := strings.CutPrefix(p, real+string(filepath.Separator)); ok && typed != real {
			return filepath.Join(typed, rest)
		}
		return p
	}
}

// warnings prints what the runs of a comparison warn of, each warning once:
// a rule that is slow on a package is mostly slow on both sides, and a run
// can be repeated.
type warnings struct {
	w         io.Writer
	reference string
	mu        sync.Mutex // several golyzes warn at any time
	seen      map[string]bool
}

// Write is given one warning a call, by the run on the working tree.
func (w *warnings) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.seen[string(p)] {
		w.seen[string(p)] = true
		return w.w.Write(p)
	}
	return len(p), nil
}

// before prints a warning of a run on the state before the change.
func (w *warnings) before(warning string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.seen[warning] {
		w.seen[warning] = true
		fmt.Fprintf(w.w, "golyze: at %s: %s", w.reference, strings.TrimPrefix(warning, "golyze: "))
	}
}

// move is where a module was before the change, when the change moved it.
type move struct{ from, to string }

// before returns what a directory was before the change.
func (m move) before(dir string) string {
	rel, err := filepath.Rel(m.to, dir)
	if m.from == m.to || err != nil || !filepath.IsLocal(rel) {
		return dir
	}
	return filepath.Join(m.from, rel)
}

func findMove(repo *changed.Repo, ref changed.Reference, diff func() (*changed.Diff, error), module string) (move, error) {
	name, ok := repo.Rel(filepath.Join(module, "go.mod"))
	if !ok || repo.Has(ref, name) {
		return move{}, nil
	}
	d, err := diff()
	if err != nil {
		return move{}, err
	}
	from, err := repo.ModuleBefore(ref, d, module)
	if from == "" || err != nil {
		return move{}, err
	}
	return move{from: from, to: module}, nil
}

// moduleOf returns the directory of the module that dir is in, or "".
func moduleOf(repo *changed.Repo, dir string) (string, error) {
	for {
		if load.IsModuleRoot(dir) {
			mod := filepath.Join(dir, "go.mod")
			if _, ok := repo.Rel(mod); !ok {
				return "", &changed.ReferenceError{Msg: fmt.Sprintf("golyze cannot compare a module whose go.mod is outside the git repository (%s)", mod)}
			}
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// names reports whether a pattern is one of patterns.
func names(patterns []string, p string) bool {
	return slices.ContainsFunc(patterns, func(q string) bool { return path.Clean(q) == path.Clean(p) })
}

// splitPattern returns the directory that a package pattern starts from, for a
// run in dir, and what follows it. An import path starts from dir.
func splitPattern(dir, p string) (from, rest string) {
	if !filepath.IsAbs(p) && !strings.HasPrefix(p, ".") {
		return dir, p
	}
	if i := strings.Index(p, "..."); i >= 0 {
		i = strings.LastIndex(filepath.ToSlash(p[:i]), "/") + 1
		p, rest = p[:i], "/"+p[i:]
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p), rest
	}
	return filepath.Join(dir, p), rest
}

// below returns the pattern, for a run in dir, for the packages of a module.
func below(dir, module string) string {
	rel, err := filepath.Rel(dir, module)
	if err != nil {
		return filepath.ToSlash(module) + "/..."
	}
	switch rel = filepath.ToSlash(rel); {
	case rel == ".":
		return "./..."
	case rel != ".." && !strings.HasPrefix(rel, "../"):
		rel = "./" + rel
	}
	return rel + "/..."
}

// findings is what golyze internal-findings writes. While it runs it also
// prints values that hold only a Warning.
type findings struct {
	Warning string
	Issues  []report.Issue
	Errors  []string
	Untyped []string
	// ImportsUntyped and Failed are those of the engine's Result.
	ImportsUntyped, Failed []string
	// ModuleDirs is that of the engine's Result.
	ModuleDirs []string
	// Toolchain is that of the engine's Result.
	Toolchain string
	// OldGo is the result with the `go` lines, build constraints and file names from
	// before the change, when it raised a line or brought a file into the build. This
	// one is then with the lines of now, and for such a file with it in the build.
	OldGo *findings
	// Unmatched are the patterns that matched nothing, and Err is why the
	// run failed; with either there is no result.
	Unmatched []string
	Err       string
	// Config: Err is a mistake in a configuration.
	Config bool
	// Part is the result with -part, in place of the lists above.
	Part *engine.Part
	// Slow says that the process had too little memory.
	Slow *memory.Slow
}

// checked returns a function that reports whether the run linted a file, by its path in
// the working tree: not in a module that it did not have, nor in a package that did not
// type-check.
func (f *findings) checked(tree *changed.Tree) func(file string) bool {
	untyped := map[string]bool{}
	for _, name := range f.Untyped {
		untyped[name] = true
	}
	return func(file string) bool {
		at := tree.Path(file)
		return !untyped[at] && slices.ContainsFunc(f.ModuleDirs, func(module string) bool {
			dir, err := filepath.Rel(module, filepath.Dir(at))
			return err == nil && filepath.IsLocal(dir) && baseline.InModule(module, filepath.ToSlash(dir))
		})
	}
}

// lintBefore lints the state before the change in a golyze of its own,
// because linters, and the go command that they run, look at the working
// directory, and some keep what they found for the whole process. After a raised `go`
// line, it does so once more: with the later lines, as the code is judged now, and with
// its own, for the number of the findings that only the raise shows and for the packages
// that it breaks. When the change brought files into the build, it lints the code another
// time with them, for the findings in these files. With a package that does not type-check
// after a change of `builds`, it asks the code with its own tags.
func lintBefore(o engine.Options, places *changed.Places, repo *changed.Repo, ref changed.Reference, run changed.Run, moved move, now conditions, warn func(string)) (*findings, *changed.Tree, error) {
	run.Was = moved.before(run.Dir)
	if o.CacheDir != "" {
		var err error
		if run.CacheDir, err = filepath.Abs(o.CacheDir); err != nil {
			return nil, nil, err
		}
	}
	tree, err := repo.Before(ref, run)
	if err != nil {
		return nil, nil, err
	}
	once := treeRun{o: o, places: places, tree: tree, was: run.Was, warn: warn}.lint
	res, err := func() (*findings, error) {
		if err := errors.Join(now.raised.find(tree), now.into.find(tree)); err != nil {
			return nil, err
		}
		later := now.raised.later()
		var oldArgs, args []string
		if len(later) > 0 {
			lines, err := json.Marshal(later)
			if err != nil {
				return nil, err
			}
			oldArgs, args = []string{"-old-go"}, []string{"-raise-go", string(lines)}
		}
		asIs := func(*exec.Cmd) {}
		old, err := once(asIs, oldArgs...)
		if err != nil {
			return nil, err
		}
		withTags := func(tags []string) (*findings, error) {
			return once(func(cmd *exec.Cmd) { tree.SetTags(cmd, tags) }, oldArgs...)
		}
		if len(later) == 0 && len(now.into.Files) == 0 {
			return now.into.whereTagsBreak(old, tree, withTags)
		}
		inToolchain := asIs
		// go can have taken another toolchain for the later line, whose standard
		// library has findings of its own.
		if len(later) > 0 && old.Toolchain != "" && old.Toolchain != now.raised.now.Toolchain {
			inToolchain = func(cmd *exec.Cmd) {
				cmd.Env = append(cmd.Env, "GOTOOLCHAIN="+now.raised.now.Toolchain+"+auto")
			}
		}
		res := old
		if len(later) > 0 {
			if res, err = once(inToolchain, args...); err != nil {
				return nil, err
			}
		}
		if len(now.into.Files) > 0 {
			var found *findings
			if err := tree.With(now.into.IntoBuild, func() (err error) {
				found, err = once(inToolchain, append(args, "-files", now.into.Key())...)
				return err
			}); err != nil {
				return nil, err
			}
			res = now.into.asItWas(found, res)
		}
		res.OldGo = old
		return now.into.whereTagsBreak(res, tree, withTags)
	}()
	if err != nil {
		tree.Close()
		return nil, nil, err
	}
	return res, tree, nil
}

// treeRun lints a tree with the patterns of o, which are for a run in was.
type treeRun struct {
	o      engine.Options
	places *changed.Places
	tree   *changed.Tree
	was    string
	warn   func(string)
}

// lint runs golyze internal-findings with these further flags. set completes its command.
func (r treeRun) lint(set func(cmd *exec.Cmd), more ...string) (*findings, error) {
	if !r.tree.Module() {
		return &findings{}, nil // the change made the module
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	var patterns []string
	for _, p := range r.o.Patterns {
		if p, ok := r.tree.Pattern(r.was, p); ok {
			patterns = append(patterns, p)
		}
	}
	args := []string{findingsCommand.name, "-start", r.o.Dir, "-cache", r.tree.CacheDir, "-j", strconv.Itoa(r.o.Procs), "-tree", r.tree.Path(string(filepath.Separator))}
	if r.o.Config != nil {
		args = append(args, "-config", r.o.Config.Path)
	}
	if r.o.Log != nil {
		args = append(args, "-v")
	}
	args = append(args, more...)
	for len(patterns) > 0 {
		cmd := r.tree.Command(exe, slices.Concat(args, []string{"--"}, patterns)...)
		set(cmd)
		res, err := lintIn(r.tree, r.places, r.o.Log, r.warn, cmd)
		if err != nil || len(res.Unmatched) == 0 {
			return res, err
		}
		// They name packages that the change added.
		left := slices.DeleteFunc(slices.Clone(patterns), func(p string) bool { return names(res.Unmatched, p) })
		if len(left) == len(patterns) {
			return nil, fmt.Errorf("%q match no packages", res.Unmatched)
		}
		patterns = left
	}
	return &findings{}, nil
}

// placedIn returns where the files of tree, a copy of the file system's root,
// are now, which decides what applies to them. It takes that from moved alone,
// which is part of the key of a cached run. start is where the run on the
// working tree was started.
func placedIn(tree, start string, moved *changed.Places) config.Place {
	// The Go rules of this golyze are known by the paths that start leads to.
	spell := func(dir string) string { return dir }
	if real, err := filepath.EvalSymlinks(start); err == nil {
		spell = spelling(start, real)
	}
	return func(dir string, goMod bool) string {
		rel, err := filepath.Rel(tree, dir)
		if err != nil || !filepath.IsLocal(rel) {
			return dir
		}
		dir = filepath.Join(string(filepath.Separator), rel)
		if goMod {
			return spell(cmp.Or(moved.Modules[dir], dir))
		}
		return spell(cmp.Or(moved.Packages[dir], dir))
	}
}

// lintIn runs golyze internal-findings, a command of the tree.
func lintIn(tree *changed.Tree, places *changed.Places, log io.Writer, warn func(string), cmd *exec.Cmd) (*findings, error) {
	res, err := readFindings(cmd, findingsInput{Places: *places}, log, func(warning string) { warn(tree.Original(warning)) })
	if err != nil {
		return nil, errors.New(tree.Original(err.Error()))
	}
	if res.Err != "" {
		err := errors.New(tree.Original(res.Err))
		if res.Config {
			err = &engine.ConfigError{Err: err}
		}
		return nil, err
	}
	for i := range res.Issues {
		res.Issues[i].Text = tree.Original(res.Issues[i].Text)
	}
	for i := range res.Errors {
		res.Errors[i] = tree.Original(res.Errors[i])
	}
	return res, nil
}

// leftPipe reads what a process has written to a pipe. Once the process has
// ended, no read waits long for more: another can hold the pipe open.
type leftPipe struct {
	*os.File
	ended atomic.Bool
}

func (p *leftPipe) limit() { _ = p.SetReadDeadline(time.Now().Add(2 * time.Second)) }

func (p *leftPipe) end() {
	p.ended.Store(true)
	p.limit() // for a read that waits now
}

// Read starts the time anew, since the reader can have been busy for longer.
func (p *leftPipe) Read(b []byte) (int, error) {
	if p.ended.Load() {
		p.limit()
	}
	return p.File.Read(b)
}

// readFindings runs a golyze internal-findings.
func readFindings(cmd *exec.Cmd, input any, log io.Writer, warn func(string)) (*findings, error) {
	return readResult[findings](cmd, input, log, warn)
}

// readResult runs a hidden golyze command and returns what it writes to -out. What
// it prints goes to log, or without one into the error when it fails.
//
// A process that a Go rule started can outlive it with what it inherited: the
// pipe of the findings, as long as the rule's package is being initialized, and
// the standard error. So nothing here waits for the end of either.
func readResult[T any, R interface {
	*T
	warning() string
	slow() *memory.Slow
}](cmd *exec.Cmd, input any, log io.Writer, warn func(string)) (*T, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if log != nil {
		cmd.Stderr = log
	}
	// The findings do not come by the standard output, to which a Go rule can
	// print as early as its package's initialization.
	cmd.Stdout = cmd.Stderr
	cmd.WaitDelay = time.Second
	if os.Getenv("GOLYZE_CACHE") != "" {
		// The command can run elsewhere, where a relative path leads elsewhere.
		cmd.Env = append(cmd.Environ(), "GOLYZE_CACHE="+cache.DefaultDir())
	}
	r, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	in := &leftPipe{File: r}
	defer func() { _ = in.Close() }()
	defer func() { _ = out.Close() }()
	// This one ends when this process does, however that ends. It is not the
	// standard input, for whose end a rule would wait.
	places, alive, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer func() { _ = places.Close() }()
	defer func() { _ = alive.Close() }()
	cmd.ExtraFiles = append(slices.Clone(cmd.ExtraFiles), places, out)
	fd := 2 + len(cmd.ExtraFiles)
	cmd.Args = slices.Insert(cmd.Args, 2, "-in", strconv.Itoa(fd-1), "-out", strconv.Itoa(fd))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_, _ = places.Close(), out.Close()
	ended := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		in.end()
		// What it left can hold the other end, and never read.
		_ = alive.Close()
		ended <- err
	}()
	// When it is gone, what it printed says why.
	_ = json.NewEncoder(alive).Encode(input)
	res := R(new(T))
	lines := json.NewDecoder(in)
	for err = lines.Decode(res); err == nil && res.warning() != ""; err = lines.Decode(res) {
		warn(res.warning())
		res = new(T)
	}
	if err == nil {
		memory.Note(res.slow())
		// The line's end, without which it could not finish writing.
		_, _ = io.ReadFull(io.MultiReader(lines.Buffered(), in), make([]byte, 1))
	}
	_ = in.Close()
	exit := <-ended
	if errors.Is(exit, exec.ErrWaitDelay) {
		exit = nil // it ended well
	}
	if exit == nil && err != nil {
		exit = fmt.Errorf("it ended without a result: %w", err)
	}
	if exit != nil {
		if stderr.Len() > 0 {
			exit = fmt.Errorf("%w: %s", exit, stderr.String())
		}
		return nil, exit
	}
	return res, nil
}

// pipes opens what readResult hands to a process.
func pipes(in, out int) (*os.File, *os.File) {
	syscall.CloseOnExec(out)
	return inputPipe(in), os.NewFile(uintptr(out), "result")
}

// inputPipe opens the pipe that another golyze writes to. The processes that
// this one starts must not keep it.
func inputPipe(fd int) *os.File {
	syscall.CloseOnExec(fd)
	return os.NewFile(uintptr(fd), "input")
}

func (f *findings) warning() string { return f.Warning }

func (f *findings) slow() *memory.Slow { return f.Slow }

// findingsInput is what golyze internal-findings reads.
type findingsInput struct {
	Places changed.Places // for a run in the copy of a repository
	// The run is a part of one with edited files, as a pass of --fix is.
	passFiles
	LeaveOutUnbuilt bool
	Listed          bool
}

// findingsCommand lints for another golyze: in the copy of a repository for
// runChanged, or the files that need its Go rules for golyzes.
var findingsCommand = command{
	name:    "internal-findings",
	usage:   "golyze internal-findings [flags] [packages]",
	hidden:  true,
	maxArgs: anyArgs,
	setup: func(fs *flag.FlagSet) runFunc {
		cfgPath := fs.String("config", "", "configuration file for every file")
		tree := fs.String("tree", "", "copy of the file system's root that the packages are in; -in says where they are in the original")
		part := fs.Bool("part", false, "lint only the files that need the Go rules of this golyze")
		fresh := fs.Bool("fresh", false, "with -part, tell what this golyze could report on")
		sole := fs.String("sole", "", "with -part, the only rules that have to run, with a comma between them")
		held := fs.Bool("held", false, "with -sole, also the findings of the rule that golyze run holds back")
		raiseGo := fs.String("raise-go", "", "with -tree, later go lines to lint main modules with, as a JSON object by module path")
		files := fs.String("files", "", "with -tree, a key of the files that the tree has only for this run")
		oldGo := fs.Bool("old-go", false, "with -tree, judge premises by the go lines there")
		own := fs.String("own", "", "with -tree, the root of a repository whose files there have the configurations that are there too")
		start := fs.String("start", "", "with -tree, directory where the run on the working tree was started")
		cacheDir := fs.String("cache", "", "cache directory; none runs without a cache")
		procs := fs.Int("j", 0, "parallelism (0: GOMAXPROCS)")
		verbose := fs.Bool("v", false, "print phase timings to stderr")
		timing := fs.Bool("timing", false, "with -part, tell what the rules cost")
		names := fs.Bool("names", false, "lint nothing and name the Go rules of this golyze")
		inFD := fs.Int("in", 0, "file descriptor to read where files are from, and whose end ends this process")
		outFD := fs.Int("out", 1, "file descriptor to write the findings to")
		return func(inv invocation) int {
			stopped := stopSignal()
			go func() { <-stopped; endSelf() }()
			in, results := pipes(*inFD, *outFD)
			others := &golyzes{}
			if *tree != "" {
				others.lock = changed.KeepLock()
				others.args = []string{"-tree", *tree, "-start", *start}
				if *raiseGo != "" {
					others.args = append(others.args, "-raise-go", *raiseGo)
				}
				if *files != "" {
					others.args = append(others.args, "-files", *files)
				}
				if *oldGo {
					others.args = append(others.args, "-old-go")
				}
				if *own != "" {
					others.args = append(others.args, "-own", *own)
				}
			}
			var input findingsInput
			err := json.NewDecoder(in).Decode(&input)
			if err == nil && len(input.Edited) > 0 {
				err = input.check()
			}
			if err != nil {
				printError(inv.stderr, err)
				return 2
			}
			go func() {
				// Whoever waits for the findings is gone.
				_, _ = io.Copy(io.Discard, in)
				input.remove()
				endSelf()
			}()
			out := json.NewEncoder(results)
			if *names {
				if err := out.Encode(findings{Part: &engine.Part{Rules: engine.GoRuleNames()}}); err != nil {
					printError(inv.stderr, err)
					return 2
				}
				return 0
			}
			o := engine.Options{Patterns: inv.args, Procs: *procs, CacheDir: *cacheDir, Compare: !*part, Warn: &warningEncoder{out: out}, Part: *part, Fresh: *fresh, Timing: *timing && *part, Progress: !*part, KeepAtImports: *tree != "" && !*part, Listed: input.Listed, Edited: input.Edited, LeaveOutUnbuilt: input.LeaveOutUnbuilt, SkipUnread: true, TempDir: input.Temp, OldGo: *oldGo, Files: *files}
			if *raiseGo != "" {
				if err := json.Unmarshal([]byte(*raiseGo), &o.RaiseGo); err != nil {
					printError(inv.stderr, err)
					return 2
				}
			}
			if *sole != "" {
				o.Rules, o.Sole = strings.Split(*sole, ","), true
				o.Held = *held
			}
			if !*part {
				others.places = &input.Places
				o.Golyzes = others
			}
			if *verbose {
				o.Log, others.stderr = inv.stderr, inv.stderr
			}
			stop := func() []byte { return nil }
			if o.Timing {
				var err error
				if stop, err = startCPUProfile(""); err != nil {
					printError(inv.stderr, err)
					return 2
				}
			}
			var found findings
			res, err := findingsOf(o, placement{config: *cfgPath, tree: *tree, start: *start, own: *own}, &input.Places)
			profile := stop()
			if err == nil && res.Times != nil && res.Part != nil {
				res.Part.Times, err = res.Times.Table(profile)
			}
			if err != nil {
				found.Err = err.Error()
				var ce *engine.ConfigError
				if ue, ok := errors.AsType[*engine.UsageError](err); ok {
					found = findings{Unmatched: ue.Patterns}
				}
				found.Config = errors.As(err, &ce)
			} else if found.Part = res.Part; found.Part == nil {
				found.Issues, found.Untyped, found.ModuleDirs, found.Toolchain = res.Issues, res.Untyped, res.ModuleDirs, res.Toolchain
				found.ImportsUntyped, found.Failed = res.ImportsUntyped, res.Failed
				for _, e := range res.Errors {
					found.Errors = append(found.Errors, e.Error())
				}
			}
			found.Slow = memory.Report()
			if err := out.Encode(found); err != nil {
				printError(inv.stderr, err)
				return 2
			}
			return 0
		}
	},
}

// warningEncoder prints what a run warns of as findings.
type warningEncoder struct {
	mu  sync.Mutex // the parts of a run warn at any time
	out *json.Encoder
}

func (w *warningEncoder) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(p), w.out.Encode(findings{Warning: string(p)})
}

// placement are the flags of findingsCommand by which it finds configurations.
type placement struct{ config, tree, start, own string }

func findingsOf(o engine.Options, at placement, places *changed.Places) (*engine.Result, error) {
	var err error
	if o.Dir, err = os.Getwd(); err != nil {
		return nil, err
	}
	key, err := json.Marshal(places)
	if err != nil {
		return nil, err
	}
	if at.own != "" {
		if o.Configs, err = ownConfigs(at.tree, at.own, at.config); err != nil {
			return nil, &engine.ConfigError{Err: err}
		}
		return lintOld(o, at.tree)
	}
	o.Configs = config.Nearest(engine.Presets)
	if at.config != "" {
		c, err := config.Load(at.config, engine.Presets)
		if err != nil {
			return nil, err
		}
		o.Configs = config.Every(c)
	}
	if at.tree == "" {
		return engine.Run(o)
	}
	o.Configs = o.Configs.For(placedIn(at.tree, at.start, places), string(key)).WithOldIDs(places.OldIDs)
	return lintOld(o, at.tree)
}

func lintOld(o engine.Options, tree string) (*engine.Result, error) {
	res, err := engine.Run(o)
	if err == nil && checkOld != nil {
		err = checkOld(res, tree, o.Dir)
	}
	return res, err
}

// checkOld looks at each run on the old code in the tests. Users have no such check:
// a comparison that is a little off helps them more than none.
var checkOld func(res *engine.Result, tree, dir string) error
