// Package engine runs one lint: load, type-check, analyze, report.
package engine

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/gcexportdata"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/rulescan"
	"github.com/golyze/golyze/internal/stdfacts"
)

// AbsentFiles knows the files that are only left out of the working tree. It is not
// asked when nothing changed since the last run, its own files included.
type AbsentFiles interface {
	// Absent reports whether the file of an entry of a module's record is one.
	Absent(module string, e baseline.Entry) bool
	// Read returns the files that the answers so far came from, as they were before.
	// The Info of one that did not exist is nil.
	Read() []baseline.File
}

// Options for one run.
type Options struct {
	Dir      string
	Patterns []string
	// Config applies to every file. Without it, each file has the
	// configuration that Configs finds.
	Config  *config.Config
	Configs *config.Lookup
	// Golyzes lint the files whose Go rules this golyze does not have, which
	// are an error without it.
	Golyzes Golyzes
	// Part lints only the files whose configuration needs the Go rules of
	// this golyze, for a run that lints the others and has checked all
	// configurations. Result.Part is then the result.
	Part  bool
	Procs int
	// Log receives phase timings when non-nil.
	Log io.Writer
	// Warn receives, during the run, what a user should know before it
	// ends, such as a rule that has not returned for long; nil is quiet.
	Warn io.Writer
	// Timing asks for Result.Times (costs a little).
	Timing bool
	// Progress has a run that takes long say on Warn how far it is, and asks for
	// Result.Times of such a run, which then leave out how it began.
	Progress bool
	// Labels tags CPU profile samples with the analyzer's name.
	Labels bool
	// CacheDir holds results between runs; empty runs without a cache.
	CacheDir string
	// Compare makes a result that can be compared with another run's: every
	// finding, with the related information that the baseline counts, and Files.
	Compare bool
	// Baseline leaves out the findings within the committed record of each
	// module.
	Baseline bool
	// Fewer asks for Result.OfBaseline.Fewer. The run must cover whole modules.
	Fewer bool
	// Absent tells what is not gone for Baseline and Fewer although its file is. A nil
	// one knows of none.
	Absent AbsentFiles
	// Fresh lints also when nothing changed since the last run, so that the
	// result has everything. Results of packages still come from the cache.
	Fresh bool
	// readAll takes no answer about a file from the run before.
	readAll bool
	// Fixes asks for the fixes of the issues (see report.Issue.Fix), which a
	// result without a change since the last run leaves out otherwise.
	Fixes bool
	// Edited is the text to take for Go files of the main modules, by path,
	// over the one they have. A file need not be on disk. Such a run is not one
	// without a change.
	Edited map[string][]byte
	// LeaveOutUnbuilt leaves out an Edited file that is in no package of the
	// run, and names it in Result.LeftOut, where the run would fail.
	LeaveOutUnbuilt bool
	// SkipUnread passes over the Go files that go cannot read, and the targets
	// that it cannot import, where the run would fail: for the code before a
	// change, which may be what corrects them, while code is written, and for a
	// run that belongs to one that has looked. One without permission still
	// fails it.
	SkipUnread bool
	// TempDir is where a run with Edited writes them, or empty for the
	// default directory for temporary files.
	TempDir string
	// Listed asks for Result.Listed, Result.TypeErrors and Result.Hidden, which
	// a run that finds no change does not know, so it never stops there.
	Listed bool
	// Rules leaves out the findings of every other rule, and asks for
	// Result.RuleLevels. All rules still run, so that a comment of another one is
	// not taken for unused. With Compare, the findings are all there, for the
	// comparison.
	Rules []string
	// Sole: a run that has to compute many packages runs Rules only. One that
	// finds the results of a run of all rules in the cache takes those. With
	// Compare, the result still has nothing of the others.
	Sole bool
	// Held asks also for the findings of the one rule in Rules that golyze run holds
	// back, as if no comment, override, glob of ignores or generated file did. It
	// implies Sole. See HeldBack.
	Held bool
	// RaiseGo has, by the path of a main module, a later `go` line to lint it with
	// than that of its go.mod: for the code before a change that raised it.
	RaiseGo map[string]string
	// OldGo judges a premise by the `go` line that the module of the package has
	// here, and by the rest of the go.mod that the package has now (see goModNow).
	OldGo bool
	// Files tells apart the runs on a directory whose files are others for a while, so
	// that each finds its result of before.
	Files string
	// Within narrows the files of Result.RuleLevels, and those that fail the run
	// because go cannot read or import them, for a run whose patterns are wider
	// than what it reports.
	Within *Targets
	// Named are the arguments as they were written. A directory or package
	// among them of which the build has no Go file is a usage error. Patterns
	// can also have the directory of a named file, which is none.
	Named []string
	// Workspace: Patterns are the modules of the workspace with code, one by one, and
	// Result.NotLinted is that of the target `work`.
	Workspace bool
	// KeepAtImports keeps the issues with report.Issue.ReportedIn, as Within
	// does: for the code before a change, which is compared with a run that has
	// them. It also has Result.ImportsUntyped set.
	KeepAtImports bool
	// CopyBelow is the directory that the run has a copy of the file system's root in, if it
	// is in a copy of a repository.
	CopyBelow string
	// checkout is where the run is, if it shares cache entries with others.
	checkout checkout
	// read reads a file of the run by the path it has there or, as the output
	// of cgo names it, outside: with Edited applied.
	read func(string) ([]byte, error)
}

// Unshown is a finding of a Go rule at shadow without a position in a Go or
// assembly file
// or go.mod. At warning and error it is one of Result.Errors.
type Unshown struct{ Rule, Package, Text string }

// distinctUnshown sorts found and keeps one for each rule and package, which is
// linted with and without its tests.
func distinctUnshown(found []Unshown) []Unshown {
	slices.SortFunc(found, func(a, b Unshown) int {
		return cmp.Or(strings.Compare(a.Rule, b.Rule), strings.Compare(a.Package, b.Package), strings.Compare(a.Text, b.Text))
	})
	return slices.CompactFunc(found, func(a, b Unshown) bool { return a.Rule == b.Rule && a.Package == b.Package })
}

// Kept is what a run finds that one without a change since returns too: the
// manifest holds it as it is.
type Kept struct {
	Issues issueList
	// RuleLevels has the highest level of each of Options.Rules in the files
	// that are reported on.
	RuleLevels map[string]config.Level
	// InBaseline is the number of findings that Options.Baseline left out, as the
	// baseline counts them.
	InBaseline int
	OfBaseline OfBaseline
	// Checked is the number of package directories that the run lints.
	Checked int
	// NotLinted has the directories that the patterns reach into and no run lints.
	NotLinted report.NotLinted
	// Unanalyzed are the files that no analyzer needing types ran on, since their
	// package or one that it imports has errors, of those that the patterns cover
	// and no configuration ignores.
	Unanalyzed []string
	// Excluded are the files that the build leaves out, of a comparison or a run with
	// OfBaseline.Fewer. With Options.Held, those of directories without a package are
	// among them.
	Excluded []string
	// Linted are the directories of the packages that the run lints, of a comparison,
	// also of those that Packages lacks since a target names a dependency.
	Linted []string
	// Untyped are the files of the packages that did not parse or type-check,
	// where findings can be missing.
	Untyped []string
	// ImportsUntyped are the files of the packages that import, directly or
	// indirectly, one with a file in Untyped, so facts that they take from it
	// can be missing. Set only with Options.KeepAtImports.
	ImportsUntyped []string
	// Failed are the rules that could not run on some package.
	Failed []string
	// Configs are the .golyze.yaml files that apply to a file that the run linted or
	// to the go.mod of its module.
	Configs []string
	// Suppressed are the findings that a //golyze:ignore comment covers, of a run with
	// Compare.
	Suppressed issueList
	// Suppressions are the //golyze:ignore comments, of a run with Compare.
	Suppressions []Suppression
	// Unshown are the findings at shadow, of a run with Compare, that golyze
	// cannot show: one for each rule and package, by rule and then by package.
	Unshown []Unshown
	// ModuleDirs are the directories of the main modules.
	ModuleDirs []string
	// ModuleConfigs are, by those, the .golyze.yaml files that apply to the linted
	// files of the module and its go.mod, the nearest to that first.
	ModuleConfigs map[string][]string
	// Packages are, by those, the directories of the linted packages.
	Packages map[string][]string
	// NotNeeded are the rules whose premise does not hold, per module.
	NotNeeded []report.NotNeeded
	// Tags are the build tags of the run.
	Tags []string
	// GoBuild tells the build of the run, with its tags, from others.
	GoBuild string
	// Toolchain is the version of the Go installation, such as go1.27.5, or empty
	// when it is not known.
	Toolchain string
	// Golyzes are the others that linted a part.
	Golyzes []golyzeWith
	// Safe is the number of issues that have a safe fix, set also when the issues
	// come without their fixes.
	Safe int
}

// Result of one run. Only Kept, Errors, Files and Unlinted are there when
// nothing changed since the last run (see manifest.result).
type Result struct {
	Kept
	// Times is what the rules cost, with Options.Timing.
	Times *Times
	// Unlinted says why each named file is not linted when Checked is none.
	Unlinted []report.Unlinted
	// Errors are failures that stop analysis of some package: type errors
	// in linted code are reported as issues instead.
	Errors []error
	// Files are the files the run depended on outside the module cache and
	// the standard library, set only with Options.Compare. Some may not
	// exist.
	Files []string
	// Headers are what the C compiler read for the packages that use cgo, but
	// for those of the toolchain, set only with Options.Compare.
	Headers []string
	Part    *Part
	sight   *sight // with Options.Fresh
	// Listed are the packages of the main modules, set only with
	// Options.Listed, as are TypeErrors, those in linted packages and in those
	// with an edited file when there is one, and Hidden, the findings that the
	// baseline allows.
	Listed     []Package
	TypeErrors []TypeError
	Hidden     []report.Issue
	// LeftOut are the Edited files that Options.LeaveOutUnbuilt left out,
	// sorted.
	LeftOut []string
}

// result is what a run of o without a change since the one of m returns.
func (m *manifest) result(o Options, t *targets) *Result {
	res := &Result{Kept: m.Kept}
	if res.Checked == 0 {
		res.Unlinted = t.nothing()
	}
	for _, e := range m.Errors {
		res.Errors = append(res.Errors, errors.New(e))
	}
	if o.Compare {
		for _, st := range m.Files {
			res.Files = append(res.Files, st.Path)
		}
		res.Headers = userHeaders(m.CHeaders)
	}
	return res
}

// Renamed is a baseline.Renamed with the index in Result.Issues of the first finding
// of the new entry.
type Renamed struct {
	baseline.Renamed
	Issue int
}

// Package is what a run found of a package, or of a variant of it with its
// tests.
type Package struct {
	ID, Path, Dir string
	// Root: the run linted it, and did not only read it for others.
	Root bool
	// Untyped: it did not parse or type-check, or imports one that did not.
	Untyped bool
	// Imports are the IDs of the listed packages it imports: those of the main
	// modules, and others that import one of them.
	Imports []string
}

// TypeError is a type error at an offset in a file.
type TypeError struct {
	File    string
	Offset  int
	Message string
	// Newer: no error for golyze, which type-checks with the standard library of
	// the installed Go, but a use of a symbol of it that the file's Go version
	// does not have. The text without fixes can have such uses too.
	Newer bool
}

// contentHash is report.IDOf, so that the ID of a text that was analyzed can be
// compared with the hash of its file.
func contentHash(src []byte) cache.Key { return cache.Key(report.IDOf(src)) }

// ConfigError is a problem in the configuration (exit code 2).
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }

// Presets resolves golyze's built-in presets, golyze:recommended and golyze:modern.
func Presets(name string) (map[string]config.Rule, error) {
	if name != config.Recommended && name != config.Modern {
		linter, _ := strings.CutSuffix(strings.TrimPrefix(name, "golyze:"), "/all")
		text := ""
		if linters.Get(linter) == nil {
			text = notBuiltIn
		}
		return nil, fmt.Errorf("unknown preset %q: there are golyze:recommended and golyze:modern, and every other rule is turned on by its ID%s", name, text)
	}
	out := map[string]config.Rule{}
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			switch {
			case name == config.Recommended && c.Recommended():
				out[c.ID()] = config.Rule{Level: config.Error, Source: name, NotInTests: !c.RecommendedInTests()}
			case name == config.Modern && c.Modern():
				out[c.ID()] = config.Rule{Level: config.Error, Source: name}
			}
		}
	}
	return out, nil
}

// notBuiltIn ends the error for a linter or a rule in .golyze.yaml that golyze
// does not have. It is the same for every name: golyze keeps no list of linters.
const notBuiltIn = ": golyze does not have it built in; `golyze rule add <package>` adds a published go/analysis analyzer, whose rule is local/<its name>"

// Checks resolves the enabled rules of a configuration and applies their
// options to the linters. An unknown rule ID is an error at every level.
func Checks(c *config.Config) ([]*linters.Check, error) {
	f, err := configureOne(c)
	if err != nil {
		return nil, err
	}
	return f.checks, nil
}

// configureOne is configure for one configuration that applies to every file.
func configureOne(c *config.Config) (*fileOptions, error) {
	return configure([]*config.Config{c}, builtHere, func(*config.Config) use { return forFiles })
}

func builtHere(*config.Config) []string { return GoRuleModules }

// use is what a configuration of a run applies to.
type use int

const (
	// forGoMod: only a go.mod is under it. No rule runs with it, and its
	// repository rules are not read.
	forGoMod use = iota
	forFiles
	// forOthers: another golyze, which has its Go rules, lints its files. What
	// those rules have to do with is left to that one.
	forOthers
)

// configure resolves the rules that the configurations of a run enable, and
// configures the linters with their first options. built returns the directories
// of the Go rules this golyze carries for a configuration.
func configure(configs []*config.Config, built func(*config.Config) []string, uses func(*config.Config) use) (*fileOptions, error) {
	local, err := registerLocal(slices.DeleteFunc(slices.Clone(configs), func(c *config.Config) bool { return uses(c) == forGoMod }), built)
	if err != nil {
		return nil, &ConfigError{err}
	}
	f := &fileOptions{local: local, unbuilt: map[*config.Config]bool{}, enabled: map[*config.Config][]*linters.Check{}, isOn: map[*config.Config]map[*linters.Check]bool{}}
	var errs []error
	seen := map[*linters.Check]bool{}
	for _, c := range configs {
		f.unbuilt[c] = unbuiltGoRules(c, built(c))
		checks, err := f.resolve(c, uses(c))
		if err != nil {
			errs = append(errs, err)
			continue
		}
		f.enabled[c], f.isOn[c] = checks, map[*linters.Check]bool{}
		for _, chk := range checks {
			f.isOn[c][chk] = true
			if !seen[chk] {
				seen[chk] = true
				f.checks = append(f.checks, chk)
			}
		}
	}
	if len(errs) > 0 {
		return nil, &ConfigError{errors.Join(errs...)}
	}
	if err := f.configureLinters(configs); err != nil {
		return nil, &ConfigError{err}
	}
	return f, nil
}

// resolve finds the enabled rules of one configuration.
func (f *fileOptions) resolve(c *config.Config, as use) ([]*linters.Check, error) {
	var checks []*linters.Check
	on := c.Enabled()
	for _, id := range c.IDs() {
		if as == forGoMod && strings.HasPrefix(id, "local/") {
			continue
		}
		at := func(err error) error {
			entries, _ := ruleEntries(c, id)
			return fmt.Errorf("%s: %w", entryPlace(entries[0]), err)
		}
		chk, err := f.find(c, id)
		if err != nil {
			more := f.local.elsewhere(c, id)
			// A name without a linter that a rule has is that rule.
			if !strings.HasPrefix(id, "local/") && (strings.Contains(id, "/") || f.local.suggest(c, id) == "") {
				more = notBuiltIn
			}
			return nil, at(fmt.Errorf("%w%s", err, more))
		}
		if as == forOthers && (chk == nil || isGoRule(chk)) {
			continue
		}
		if chk != nil && chk.AlwaysOn {
			return nil, at(fmt.Errorf("%s cannot be set: it is always an error", id))
		}
		if err := checkFixable(c, chk); err != nil {
			return nil, err
		}
		if err := f.checkPremise(c, id, chk); err != nil {
			return nil, at(err)
		}
		if err := f.checkStyle(c, id, chk); err != nil {
			return nil, at(err)
		}
		if _, enabled := slices.BinarySearch(on, id); !enabled {
			continue
		}
		switch {
		case as == forGoMod:
			continue
		case chk == nil:
			return nil, at(fmt.Errorf("%s must be a Go rule, which this golyze was not built with", id))
		}
		checks = append(checks, chk)
	}
	return checks, nil
}

// find returns the check that a rule ID means under a configuration; see
// localRules.lookup.
func (f *fileOptions) find(c *config.Config, id string) (*linters.Check, error) {
	return f.local.lookup(c, id, f.unbuilt[c])
}

// on reports whether a configuration turns a check on for some file.
func (f *fileOptions) on(c *config.Config, chk *linters.Check) bool { return f.isOn[c][chk] }

// GoRules are the analyzers of the repository's Go rules, set in a golyze
// built with them (see golyzemain).
var GoRules []*analysis.Analyzer

// GoRuleModules are the directories of the Go rule modules that GoRules are
// from, and GoRuleCounts is the number of GoRules of each.
var (
	GoRuleModules []string
	GoRuleCounts  []int
)

// AnalyzerName is name without what analysis.Validate refuses in the Name of an
// analyzer, or empty when nothing is left.
func AnalyzerName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}
		return -1
	}, name)
	return strings.TrimLeftFunc(name, unicode.IsDigit)
}

// GoRulesHeld says why the source of GoRules does not show that their
// findings depend only on what the cutoffs know (see package rulescan).
// Empty, the Go rules take part in both cutoffs.
var GoRulesHeld []string

// GoRulesBuild says how this golyze was built with GoRules, for the log.
var GoRulesBuild string

// GoRulesHere gives the files of GoRules in a text the paths that they have in
// GoRuleModules: the compiler can have seen them in another checkout.
var GoRulesHere = func(text string) string { return text }

// goRuleHeld reports whether a Go rule is among checks and GoRulesHeld
// applies to it.
func goRuleHeld(checks []*linters.Check) bool {
	return len(GoRulesHeld) > 0 && slices.ContainsFunc(checks, isGoRule)
}

// GoRulesFollow is what the findings of GoRules can depend on besides, when
// GoRulesHeld is empty.
var GoRulesFollow rulescan.Follows

// goRuleFollows returns GoRulesFollow when a Go rule is among checks and
// GoRulesHeld does not apply, which covers more.
func goRuleFollows(checks []*linters.Check) rulescan.Follows {
	if len(GoRulesHeld) > 0 || !slices.ContainsFunc(checks, isGoRule) {
		return rulescan.Follows{}
	}
	return GoRulesFollow
}

// isGoRule reports whether c is a Go rule. A built-in check can have the same
// analyzer.
func isGoRule(c *linters.Check) bool {
	return c.Linter.Name == "local" && slices.Contains(GoRules, c.Analyzer)
}

// heldReasons shortens GoRulesHeld for the log.
func heldReasons() string {
	const limit = 3
	if n := len(GoRulesHeld) - limit; n > 0 {
		return fmt.Sprintf("%s; and %d more", strings.Join(GoRulesHeld[:limit], "; "), n)
	}
	return strings.Join(GoRulesHeld, "; ")
}

// IsWorker marks a golyze built with Go rules, which never replaces itself
// with another.
var IsWorker bool

// SourceDir returns golyze's module root; golyzemain sets it.
var SourceDir = func() string { return "" }

// PrepareHeap readies the heap for a run that analyzes packages: golyze's
// command sets it to mark the heap for huge pages. Run calls it only past
// the no-change check, whose short runs it slowed by 12 to 14%.
var PrepareHeap = func() {}

// GoRuleDirs returns the rule directories holding a Go rule module, when the
// configuration enables a local rule and this golyze does not carry Go rules yet: the
// run then needs a golyze built with them.
func GoRuleDirs(c *config.Config) []string {
	if IsWorker {
		return nil
	}
	return goRuleDirs(c)
}

// goRuleDirs is GoRuleDirs whatever golyze this is.
func goRuleDirs(c *config.Config) []string {
	mods := GoModules(c.RuleDirs)
	if len(mods) == 0 {
		return nil
	}
	if slices.ContainsFunc(c.Enabled(), func(id string) bool { return strings.HasPrefix(id, "local/") }) {
		return mods
	}
	return nil
}

// GoModules returns the rule directories that hold a Go rule module.
func GoModules(dirs []string) []string {
	var mods []string
	for _, d := range dirs {
		if load.IsModuleRoot(d) {
			mods = append(mods, d)
		}
	}
	return mods
}

// unbuiltGoRules reports whether the configuration sees Go rules that this
// golyze, whose own are those in built, was not built with.
func unbuiltGoRules(c *config.Config, built []string) bool {
	return slices.ContainsFunc(GoModules(c.RuleDirs), func(m string) bool { return !IsWorker || !slices.Contains(built, m) })
}

// suggest names the rule ID nearest to id, among those of the visible checks
// and others.
func suggest(id string, visible func(*linters.Check) bool, others ...string) string {
	ids := others
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			if visible(c) {
				ids = append(ids, c.ID())
			}
		}
	}
	return cmp.Or(byCheck(id, ids), nearest(id, ids))
}

// byCheck names the rules whose check is name, for the part of a rule ID that
// people remember, such as SA4006.
func byCheck(name string, ids []string) string {
	var found []string
	for _, id := range ids {
		if _, check, _ := strings.Cut(id, "/"); strings.EqualFold(check, name) {
			found = append(found, id)
		}
	}
	if len(found) == 0 {
		return ""
	}
	slices.Sort(found)
	return fmt.Sprintf(" (did you mean %s?)", strings.Join(found, " or "))
}

func nearest(id string, ids []string) string {
	best, bestD := "", [2]int{4}
	for _, other := range ids {
		// Of names that differ in case alone, the one with the same case is nearer.
		d := [2]int{distance(strings.ToLower(id), strings.ToLower(other)), distance(id, other)}
		if slices.Compare(d[:], bestD[:]) < 0 {
			best, bestD = other, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %s?)", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// StdFacts computes the facts bundle of the standard library for the build
// the go command in dir describes, with every analyzer golyze has.
func StdFacts(dir string) (*stdfacts.Bundle, error) {
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{"std"}, Dependencies: true})
	if err != nil {
		return nil, err
	}
	defer g.StopCgo()
	key := stdfacts.Key(g.Toolchain, g.GoEnv, nil)
	if key == "" {
		return nil, fmt.Errorf("this build cannot have a standard library bundle (toolchain %q, env %v)", g.Toolchain, g.GoEnv)
	}
	var analyzers []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			analyzers = append(analyzers, c.Analyzer)
		}
	}
	facts := driver.FactAnalyzers(analyzers)
	fset := token.NewFileSet()
	dr := driver.Run(g, driver.Options{
		Fset:        fset,
		Roots:       g.Roots,
		Sizes:       types.SizesFor("gc", g.GoEnv["GOARCH"]),
		Analyzers:   facts,
		FactsOnly:   true,
		ExportFacts: true,
	})
	// Analyzer failures are not errors here: on a package with type errors
	// (cgo packages with a faked `import "C"`) a run as a dependency fails
	// the same way and keeps the facts exported until then, and so does
	// the bundle.
	b := &stdfacts.Bundle{Key: key, Flags: stdfacts.Flags(facts), Packages: map[string][]byte{}, Types: map[string][]byte{}}
	for _, p := range g.Packages {
		if !p.Standard {
			continue
		}
		u := dr.Units[p]
		if u == nil || u.Types == nil {
			continue
		}
		b.Packages[p.PkgPath] = dr.Facts[p]
		var buf bytes.Buffer
		if err := gcexportdata.Write(&buf, fset, u.Types); err != nil {
			return nil, fmt.Errorf("%s: %w", p.PkgPath, err)
		}
		b.Types[p.PkgPath] = buf.Bytes()
	}
	return b, nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func errPos(err error) token.Position {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return list[0].Pos
	}
	return token.Position{}
}

func goarch() string {
	if a := os.Getenv("GOARCH"); a != "" {
		return a
	}
	return runtime.GOARCH
}
