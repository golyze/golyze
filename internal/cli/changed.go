package cli

import (
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pathname"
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
	// lacking says for which of notCompared, and of the packages that the targets leave
	// out, go could not download a module.
	lacking []lackingBefore
	// ignored are the hand-written files that git ignores, whose findings are in
	// neither added nor existing.
	ignored []ignoredFile
	// ignoredByHand returns those of some files with findings that are hand-written and
	// that git ignores. It is set with compared.
	ignoredByHand func(files []string) ([]changed.Ignored, error)
	// unchecked reports whether the run has no findings in a file whatever its code:
	// it is generated, no run of these modules lints it, or the change touched it and
	// the build leaves it out. It takes the name in the repository.
	unchecked func(name string) bool
	// lints reports whether a run of these modules lints a file, by the name in the
	// repository, were it part of the build.
	lints func(name string) bool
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

// writeUnchanged says that the run could not have found anything new, as after
// a push to the default branch, whose merge base is the commit itself. What
// aboutTheMachine reports is new also then.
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
func (c *comparison) writeText(w io.Writer, rel func(string) string, by ranWith) {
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
		text := strings.Join(strings.Fields(s.Text), " ")
		if len(s.Of) > 0 {
			text += " (a suppression comment of " + strings.Join(s.Of, " and ") + ")"
		}
		fmt.Fprintf(w, "new suppression: %s:%d: %s\n", name(s.File), s.Line, escape.Text(text))
	}
	for _, f := range c.notChecked {
		fmt.Fprintf(w, "not checked: %s (%s)\n", name(f), excludedReason)
	}
	for _, line := range c.notComparedLines(name) {
		fmt.Fprintf(w, "not compared: %s\n", line)
	}
	writeIgnoredFiles(w, c.ignored, rel, by)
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
		out.NewSuppressions = append(out.NewSuppressions, report.Suppression{Text: s.Text, Of: s.Of, Pos: report.Position{Filename: s.File, Line: s.Line, Column: s.Column}})
	}
	for _, f := range c.notChecked {
		out.NotChecked = append(out.NotChecked, report.NotChecked{Filename: f, Reason: excludedReason})
	}
	for _, d := range c.notCompared {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: d, Reason: c.notComparedReason(d)})
	}
	for _, f := range c.ignored {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: filepath.Dir(f.Path), Filename: f.Path, Reason: f.reason(rel)})
	}
	for _, d := range c.unknown {
		out.NotCompared = append(out.NotCompared, report.NotCompared{Dir: d, Reason: "cannot be linted at " + c.reference.Name})
	}
	return out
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
	fileOf := func(name string) string { return filepath.Join(top, filepath.FromSlash(repo.NameForGo(name))) }
	lints := func(name string) (module string, ok bool) {
		file := fileOf(name)
		module, ok = moduleIn(file)
		return module, ok && targets.Lints(module, file, isLinted[path.Dir(name)])
	}
	var all, lintable, files []string
	dirs := map[string][]string{} // the directories, by module
	generated := (&report.Processor{}).IsGenerated
	touched := diff.Changed()
	unchecked := make(map[string]bool, len(touched))
	for _, name := range touched {
		unchecked[name] = false
	}
	for _, name := range touched {
		file := fileOf(name)
		if fi, err := os.Stat(file); err != nil || !fi.Mode().IsRegular() || !strings.HasSuffix(file, ".go") && !report.IsAssembly(file) {
			continue
		}
		if !report.IsAssembly(file) { // where no comment suppresses
			all = append(all, file)
		}
		module, ok := lints(name)
		switch {
		case !report.IsAssembly(file) && generated(file):
			unchecked[name] = true
		case !ok:
			// A new one, as in testdata, can be a copy of code that moved elsewhere:
			// which of the two is the original cannot be told.
			unchecked[name] = diff.Old(name) == name
		}
		if !ok {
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
					unchecked[name] = true
				}
				if slices.Contains(files, f) {
					c.notChecked = append(c.notChecked, f)
				}
			}
		}
	}
	c.lints = func(name string) bool {
		_, ok := lints(name)
		return ok
	}
	c.unchecked = func(name string) bool {
		is, known := unchecked[name]
		if !known {
			is = !c.lints(name)
		}
		return is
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
		return repo.NewSuppressions(ref, diff, since, files, c.now.GoRuleNames(), renamed)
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
	rel, ok := pathname.Below(m.to, dir)
	if m.from == m.to || !ok {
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
