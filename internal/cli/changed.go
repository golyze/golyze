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
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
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
	word := printable(f.next)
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
	errors          []error
	// before are the failures to analyze the state before the change, where
	// findings can be missing and so count as added.
	before []string
	// suppressions are the comments that the change added, notChecked the
	// changed files that the build leaves out, and notCompared the
	// directories of the packages that did not type-check before.
	// notNeeded is that of the run on the working tree, for the targets.
	notNeeded []report.NotNeeded
	// weaker is what the change did to make golyze check less.
	weaker                  []report.Weaker
	suppressions            []changed.Suppression
	notChecked, notCompared []string
	// unknown are the directories with findings at shadow of which golyze could
	// not tell whether the change added them.
	unknown []string
	// inBaseline is the number of findings that the change added and also allows
	// in the baseline, counted before one per line is kept.
	inBaseline int
	// moves are the entries that an approved suppression may have had before.
	moves []baseline.Move
	// times is that of the run on the working tree.
	times *engine.Times
	// packages is the number of linted package directories that the targets
	// cover, and unlinted and moduleDirs are what the outcome names.
	packages   int
	unlinted   []report.Unlinted
	moduleDirs []string
	// unanalyzed is that of the run on the working tree, for the targets.
	unanalyzed []string
	// notLinted is that of the targets.
	notLinted report.NotLinted
	// options are those of the run on the working tree, and stillAdded picks
	// from its findings after edits those that the change added.
	options engine.Options
	// ruleLevels is that of the run on the working tree.
	ruleLevels map[string]config.Level
	configs    []string
	// moduleConfigs and modulePackages are those of the modules that the
	// targets cover.
	moduleConfigs, modulePackages map[string][]string
	stillAdded                    func(edits map[string]changed.Edit, now []report.Issue) ([]report.Issue, error)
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

const excludedReason = "excluded by its build constraints"

func (c *comparison) notComparedReason() string {
	return "does not type-check at " + c.reference.Name
}

// writeUnchanged says that the run could not have found anything new, as after
// a push to the default branch, whose merge base is the commit itself. A failure
// of cgo is new also then.
func (c *comparison) writeUnchanged(w io.Writer) {
	if c.unchanged && len(c.added) == 0 {
		fmt.Fprintf(w, "nothing to compare: no file differs from %s; --new=REV compares with an earlier commit\n", c.reference.Name)
	}
}

// writeText writes what follows the added findings in the text format, before
// the outcome.
func (c *comparison) writeText(w io.Writer, rel func(string) string) {
	name := func(path string) string { return printable(rel(path)) }
	for _, l := range c.weaker {
		fmt.Fprintf(w, "weaker: %s:%d: %s\n", name(l.Pos.Filename), l.Pos.Line, l.Text)
	}
	for _, s := range c.suppressions {
		fmt.Fprintf(w, "new suppression: %s:%d: %s\n", name(s.File), s.Line, printable(strings.Join(strings.Fields(s.Text), " ")))
	}
	for _, f := range c.notChecked {
		fmt.Fprintf(w, "not checked: %s (%s)\n", name(f), excludedReason)
	}
	for _, d := range c.notCompared {
		fmt.Fprintf(w, "not compared: %s (%s)\n", name(d), c.notComparedReason())
	}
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
func (c *comparison) changes() *report.Changes {
	out := &report.Changes{
		Existing:        counted(c.existing),
		Weaker:          c.weaker,
		NewSuppressions: []report.Suppression{},
		NotChecked:      []report.NotChecked{},
		NotCompared:     []report.NotCompared{},
	}
	out.Reference.Commit, out.Reference.Name = c.reference.Commit, c.reference.Name
	for _, s := range c.suppressions {
		out.NewSuppressions = append(out.NewSuppressions, report.Suppression{Text: s.Text, Pos: report.Position{Filename: s.File, Line: s.Line, Column: s.Column}})
	}
	for _, f := range c.notChecked {
		out.NotChecked = append(out.NotChecked, report.NotChecked{Filename: f, Reason: excludedReason})
	}
	for _, d := range c.notCompared {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: d, Reason: c.notComparedReason()})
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
	repo, err := changed.Open(dir)
	if err != nil {
		return nil, err
	}
	c := &comparison{}
	if c.reference, err = repo.Reference(since.rev); err != nil {
		return nil, err
	}
	warn := &warnings{w: o.Warn, reference: c.reference.Name, seen: map[string]bool{}}
	o.Warn = warn
	// Also on the returns that find nothing to compare.
	defer func() {
		if compared != nil {
			compared.added, compared.existing = report.OnlyRules(compared.added, o.Rules), report.OnlyRules(compared.existing, o.Rules)
			compared.weaker = notReported(compared.weaker, compared.added)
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
	c.errors, c.times, targets.Tags, c.options = now.Errors, now.Times, now.Tags, o
	c.ruleLevels, c.configs = now.RuleLevels, now.Configs
	c.now, c.repo = now, repo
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
	for module, dirs := range now.Packages {
		seen := map[string]bool{}
		for _, d := range dirs {
			ok, err := targets.Checks(d, now.Excluded)
			if err != nil {
				return nil, err
			}
			if ok && !seen[d] {
				seen[d] = true
				c.packages++
			}
		}
		if len(seen) > 0 {
			c.moduleDirs = append(c.moduleDirs, module)
		}
	}
	c.notLinted = targets.NotLinted(c.moduleDirs)
	spell := spelling(o.Dir, dir)
	for _, f := range now.Unanalyzed {
		ok, err := targets.CoversFile(f)
		if err != nil {
			return nil, err
		}
		if ok {
			c.unanalyzed = append(c.unanalyzed, spell(f))
		}
	}
	c.moduleConfigs, c.modulePackages = map[string][]string{}, map[string][]string{}
	for _, m := range c.moduleDirs {
		c.moduleConfigs[m], c.modulePackages[m] = now.ModuleConfigs[m], now.Packages[m]
	}
	for _, n := range now.NotNeeded {
		ok, err := targets.CoversModule(n.GoMod)
		if err != nil {
			return nil, err
		}
		if ok {
			c.notNeeded = append(c.notNeeded, n)
		}
	}
	records, err := newChangedBaseline(now)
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
	coversSuppressions := func(s *suppressedNow) (bool, error) { return s.covered(targets.Covers) }
	unapproved, toReport := records.unapproved(), false
	if o.Rules != nil && !slices.Contains(o.Rules, linters.NewSuppression) {
		unapproved = nil
	}
	for _, s := range unapproved {
		ok, err := coversSuppressions(s)
		if err != nil {
			return nil, err
		}
		if ok {
			toReport = true
			for _, f := range s.found { // an override can give their files other levels
				compares(f.Level, f.Pos.Filename)
			}
		}
	}
	weakened, err := records.configFindings(o, targets)
	if err != nil {
		return nil, err
	}
	for _, is := range issuesOf(weakened) {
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
	// The diff has only the Go files, and most changes are to one.
	c.unchanged = diff.Empty() && repo.Unchanged(c.reference)
	renamed, err := records.renamedSince(o, repo, c.reference, diff)
	if err != nil {
		return nil, err
	}
	if c.weaker, err = (&weakerChange{o: o, repo: repo, ref: c.reference, diff: diff, b: records, renamed: renamed, moduleBefore: moduleBefore(repo, c.reference, findDiff)}).find(); err != nil {
		fmt.Fprintf(warn, "golyze: cannot tell what makes golyze check less than at %s: %s\n", c.reference.Name, printable(err.Error()))
	}
	for i := range c.weaker {
		c.weaker[i].Pos.Filename = spell(c.weaker[i].Pos.Filename)
	}
	text := renamed.text(repo, diff)
	if err := c.changedFiles(repo, text, dir, now.Tags, targets, findDiff, moduleIn, now.Files); err != nil {
		return nil, err
	}
	for i, f := range c.notChecked {
		c.notChecked[i] = spell(f)
	}
	for i, s := range c.suppressions {
		c.suppressions[i].File = spell(s.File)
	}
	if c.added, err = records.newModules(o, targets, repo, c.reference, diff); err != nil {
		return nil, err
	}
	ownerless, err := records.unreadRecords(o, targets, repo, c.reference, diff)
	if err != nil {
		return nil, err
	}
	c.added = append(c.added, ownerless...)
	lost, err := lostRecords(repo, c.reference)
	if err != nil {
		return nil, err
	}
	if len(toCompare[false]) == 0 && len(lost) == 0 {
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
	run := changed.Run{Dir: dir, Typed: o.Dir, Files: now.Files, Workspace: module == "" || len(wholeModules) > 1, Diff: findDiff}
	lint := func(without []string) (*findings, *changed.Tree, error) {
		run.Without = without
		return lintBefore(then, places, repo, c.reference, run, moved, warn.before)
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
	before.Issues = slices.DeleteFunc(before.Issues, func(is report.Issue) bool { return tree.TypesOnly(is.Pos.Filename) })
	before.Suppressions = slices.DeleteFunc(before.Suppressions, func(s engine.Suppression) bool { return tree.TypesOnly(s.Pos.Filename) })
	shown := func(issues []report.Issue) []report.Issue {
		issues = slices.DeleteFunc(issues, func(is report.Issue) bool { return !covered[is] })
		return (&report.Processor{UniqByLine: true}).Finish(issues)
	}
	added, existing, gone := changed.Match(diff, tree, now.Issues, before.Issues, text)
	c.compared, c.everyAdded = true, slices.Clone(added)
	unread := map[string]bool{}
	for _, m := range tree.Now(diff, unparsed(before.Untyped, added, toReport)) {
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
		return ok && untyped[name] && (is.Rule != linters.ForeignSuppression || unread[name])
	})
	// These are often about the machine, so the reference has them too. The
	// packages would stay unchecked in every run without a word.
	unanalyzed := slices.DeleteFunc(slices.Clone(now.Issues), func(is report.Issue) bool { return !is.CgoFailed })
	added = slices.DeleteFunc(added, func(is report.Issue) bool { return is.CgoFailed })
	existing = slices.DeleteFunc(existing, func(is report.Issue) bool { return is.CgoFailed })
	was := moduleBefore(repo, c.reference, findDiff)
	old := sync.OnceValue((&engine.Result{Issues: before.Issues, ModuleDirs: before.ModuleDirs}).Entries)
	c.had = func(module string, e baseline.Entry) (bool, error) {
		from, err := was(module)
		return old()[tree.Path(from)][e] > 0, err
	}
	added, allowed, err := records.divide(added, gone, before, tree, was, renamed)
	if err != nil {
		return nil, err
	}
	c.inBaseline = len(report.Distinct(slices.DeleteFunc(allowed, func(is report.Issue) bool { return !covered[is] })))
	added = append(added, unanalyzed...)
	c.added, c.existing = append(c.added, shown(added)...), shown(existing)
	weaker, weakBefore, err := records.divideConfigs(o, weakened, repo, tree, was, renamed)
	if err != nil {
		return nil, err
	}
	if len(lost) > 0 {
		if weaker, err = records.lost(o, weaker, weakBefore, lost, targets, repo, tree, was); err != nil {
			return nil, err
		}
	}
	c.added, c.existing = append(c.added, issuesOf(weaker)...), append(c.existing, issuesOf(weakBefore)...)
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
		out = (&report.Processor{UniqByLine: true}).Finish(out)
		return out, targets.KeepFixes(out)
	}
	if err := targets.KeepFixes(c.added); err != nil {
		return nil, err
	}
	if !toReport {
		return c, nil
	}
	isAdded := c.isAdded(repo)
	news, olds, err := divideSuppressions(unapproved, suppressionsBefore{before, tree, was, renamed, isAdded, func(s engine.Suppression) bool {
		name, ok := repo.Rel(s.Pos.Filename)
		return ok && unread[name]
	}})
	if err != nil {
		return nil, err
	}
	none := func(s *suppressedNow) bool {
		ok, err := coversSuppressions(s)
		return err != nil || !ok
	}
	news, olds = slices.DeleteFunc(news, none), slices.DeleteFunc(olds, none)
	// A finding that a module has no record stands for the comments at its level
	// or below, and for no others of their entry.
	stoodFor := func(module, level string) bool { return withoutRecord(weaker, module, level) }
	left := func(s *suppressedNow, only func(engine.Suppression) bool) []report.Issue {
		return slices.DeleteFunc(s.issues(o, only), func(is report.Issue) bool { return stoodFor(s.module, is.Level) })
	}
	for _, s := range news {
		c.added = append(c.added, left(s, isAdded)...)
	}
	for _, s := range olds {
		c.existing = append(c.existing, left(s, func(engine.Suppression) bool { return true })...)
	}
	report.Sort(c.added)
	c.moves = records.moves(news, stoodFor)
	return c, nil
}

// unparsed returns those of the files whose package did not parse. It is asked
// for the comments of other tools among the findings, which the engine reads
// without types, but not in such a package. A syntax error is not always a
// finding: one in a generated file is none. With always, something else than the
// findings needs it.
func unparsed(files []string, found []report.Issue, always bool) []string {
	if !always && !slices.ContainsFunc(found, func(is report.Issue) bool { return is.Rule == linters.ForeignSuppression }) {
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

// changedFiles finds, among the changed Go files that a run checks, those
// that the build leaves out and the suppression comments added to any.
func (c *comparison) changedFiles(repo *changed.Repo, renamed func(name string, data []byte) []byte, dir string, tags []string, targets *engine.Targets, findDiff func() (*changed.Diff, error), moduleIn func(string) (string, bool), loaded []string) error {
	diff, err := findDiff()
	if err != nil {
		return err
	}
	inBuild := map[string]bool{}
	for _, f := range loaded {
		if name, ok := repo.Rel(f); ok {
			inBuild[name] = true
		}
	}
	// Spelled as dir is, which can differ from repo.Root in case.
	top := dir
	if name, ok := repo.Rel(dir); ok && name != "." {
		for range strings.SplitSeq(name, "/") {
			top = filepath.Dir(top)
		}
	}
	var all, files []string
	dirs := map[string][]string{} // the directories, by module
	for _, name := range diff.Changed() {
		file := filepath.Join(top, filepath.FromSlash(name))
		if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(file, ".go") {
			continue
		}
		all = append(all, file)
		module, ok := moduleIn(file)
		if !ok || !targets.Lints(module, file, inBuild[name]) {
			continue
		}
		if ok, err := targets.CoversFile(file); err != nil {
			return err
		} else if !ok {
			continue
		}
		files = append(files, file)
		if d := filepath.Dir(file); !slices.Contains(dirs[module], d) {
			dirs[module] = append(dirs[module], d)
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
				if slices.Contains(files, f) {
					c.notChecked = append(c.notChecked, f)
				}
			}
		}
	}
	slices.Sort(c.notChecked)
	c.suppressions, err = repo.NewSuppressions(c.reference, diff, all, files, renamed)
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
				return "", &changed.ReferenceError{Msg: fmt.Sprintf("--new cannot compare a module whose go.mod is outside the git repository (%s)", mod)}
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
	// ModuleDirs and Suppressions are those of the engine's Result.
	ModuleDirs   []string
	Suppressions []engine.Suppression
	// Unmatched are the patterns that matched nothing, and Err is why the
	// run failed; with either there is no result.
	Unmatched []string
	Err       string
	// Config: Err is a mistake in a configuration.
	Config bool
	// Part is the result with -part, in place of the lists above.
	Part *engine.Part
}

// lintBefore lints the state before the change in a golyze of its own,
// because linters, and the go command that they run, look at the working
// directory, and some keep what they found for the whole process.
func lintBefore(o engine.Options, places *changed.Places, repo *changed.Repo, ref changed.Reference, run changed.Run, moved move, warn func(string)) (*findings, *changed.Tree, error) {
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
	res, err := func() (*findings, error) {
		if !tree.Module() {
			return &findings{}, nil // the change made the module
		}
		var patterns []string
		for _, p := range o.Patterns {
			if p, ok := tree.Pattern(run.Was, p); ok {
				patterns = append(patterns, p)
			}
		}
		args := []string{findingsCommand.name, "-start", o.Dir, "-cache", tree.CacheDir, "-j", strconv.Itoa(o.Procs), "-tree", tree.Path(string(filepath.Separator))}
		if o.Config != nil {
			args = append(args, "-config", o.Config.Path)
		}
		if o.Log != nil {
			args = append(args, "-v")
		}
		for len(patterns) > 0 {
			res, err := lintIn(tree, places, o.Log, warn, slices.Concat(args, []string{"--"}, patterns))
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
	}()
	if err != nil {
		tree.Close()
		return nil, nil, err
	}
	return res, tree, nil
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

// lintIn runs golyze internal-findings in the tree.
func lintIn(tree *changed.Tree, places *changed.Places, log io.Writer, warn func(string), args []string) (*findings, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	res, err := readFindings(tree.Command(exe, args...), findingsInput{Places: *places}, log, func(warning string) { warn(tree.Original(warning)) })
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
			o := engine.Options{Patterns: inv.args, Procs: *procs, CacheDir: *cacheDir, HonorForeign: honorForeign, Compare: !*part, ExamplesHold: true, Warn: &warningEncoder{out: out}, Part: *part, Fresh: *fresh, Timing: *timing && *part, Listed: input.Listed, Edited: input.Edited, LeaveOutUnbuilt: input.LeaveOutUnbuilt, SkipUnread: true, TempDir: input.Temp}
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
			res, err := findingsOf(o, *cfgPath, *tree, *start, &input.Places)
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
				found.Issues, found.Untyped, found.ModuleDirs, found.Suppressions = res.Issues, res.Untyped, res.ModuleDirs, res.Suppressions
				for _, e := range res.Errors {
					found.Errors = append(found.Errors, e.Error())
				}
			}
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

func findingsOf(o engine.Options, cfgPath, tree, start string, places *changed.Places) (*engine.Result, error) {
	var err error
	if o.Dir, err = os.Getwd(); err != nil {
		return nil, err
	}
	key, err := json.Marshal(places)
	if err != nil {
		return nil, err
	}
	o.Configs = config.Nearest(engine.Presets)
	if cfgPath != "" {
		c, err := config.Load(cfgPath, engine.Presets)
		if err != nil {
			return nil, err
		}
		o.Configs = config.Every(c)
	}
	if tree == "" {
		return engine.Run(o)
	}
	o.Configs = o.Configs.For(placedIn(tree, start, places), string(key)).WithOldIDs(places.OldIDs)
	return engine.Run(o)
}
