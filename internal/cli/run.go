package cli

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
)

var runCommand = command{
	takesPaths: true,
	scoped:     true,
	name:       "run",
	usage:      "golyze run [flags] [paths, such as a.go, internal/db or internal/...]",
	about:      "Lint. Without paths, the whole module",
	maxArgs:    anyArgs,
	setup:      setupRun,
}

func setupRun(fs *flag.FlagSet) runFunc { return setupRunAfter(fs, nil) }

// runFlags are the flags of golyze run.
type runFlags struct {
	verbose, timing, noCache, denyWarnings bool
	procs, maxDiag                         int
	config, format                         string
	cpuProfile, trace, memProfile          string
	since                                  newFlag
	fixes                                  fixFlags
	only                                   []string
}

func (f *runFlags) declare(fs *flag.FlagSet) {
	fs.BoolVar(&f.verbose, "v", false, "print phase timings to stderr")
	fs.BoolVar(&f.timing, "timing", false, "print what each rule costs to stderr; with -v, every rule")
	fs.IntVar(&f.procs, "j", 0, "parallelism (0: GOMAXPROCS)")
	fs.StringVar(&f.config, "config", "", "use this configuration for every file")
	fs.StringVar(&f.format, "format", "text", "output format: text, json")
	fs.IntVar(&f.maxDiag, "max-diagnostics", 0, "list only this many findings (0: all)")
	fs.StringVar(&f.cpuProfile, "cpuprofile", "", "write a CPU profile to this file")
	fs.StringVar(&f.trace, "trace", "", "write an execution trace to this file")
	fs.StringVar(&f.memProfile, "memprofile", "", "write an allocation profile to this file")
	fs.BoolVar(&f.noCache, "no-cache", false, "neither read nor write results in the cache")
	fs.BoolVar(&f.denyWarnings, "deny-warnings", false, "exit with 1 for findings at warning too")
	// A name in backquotes would be shown as a value after a space.
	fs.Var(&f.since, "new", "report only what was added since the merge base with the default branch, or since REV with --new=REV")
	f.fixes.declare(fs)
	rulesFlag(fs, &f.only, "report and fix only what these `rules` find, separated by commas")
}

// check returns an error for flags that do not go together, or with dir.
func (f *runFlags) check(dir string) error {
	if !slices.Contains([]string{"text", "json"}, f.format) {
		return fmt.Errorf("unknown format %q", f.format)
	}
	if err := f.fixes.check(f.config, f.since.set); err != nil {
		return err
	}
	return f.since.checkNext(dir)
}

// asJSON reports whether findings are written as JSON. A diff has no findings.
func (f *runFlags) asJSON() bool { return f.format == "json" && !f.fixes.diff }

// setupRunAfter is setupRun for a run that reports what is left after fixes
// were written, which it asks after for. Without it, the run is any other.
func setupRunAfter(fs *flag.FlagSet, after func() (*afterFixes, error)) runFunc {
	flags := runFlags{}
	flags.declare(fs)
	return func(inv invocation) int {
		r := &running{runFlags: flags, invocation: inv, start: time.Now()}
		// After the calls that run defers, so that the outcome comes last.
		r.last = func() error { writeFailed(r.stdout, r.asJSON()); return nil }
		code, err := r.run(after)
		if err != nil {
			printError(r.stderr, err)
			code = 2
		}
		if r.last != nil {
			if err := r.last(); err != nil {
				printError(r.stderr, err)
				code = 2
			}
		}
		return code
	}
}

// running is one golyze run.
type running struct {
	runFlags
	invocation
	start time.Time
	dir   string

	lookup  *config.Lookup
	options engine.Options
	res     *engine.Result
	cmp     *comparison // with --new
	// left: the run reports what is left after fixes were written. fixed are what the
	// fixes were of, nil when there was nothing to fix.
	left  bool
	fixed *[]report.Issue
	files []fix.File // with the fixes of a diff
	// last writes the outcome. It is nil when another golyze has written it.
	last func() error
}

// run lints, fixes and writes all but the outcome, for which it leaves last.
func (r *running) run(after func() (*afterFixes, error)) (code int, err error) {
	if after != nil {
		done, err := after()
		if err != nil {
			return 0, err
		}
		r.left, r.fixed = true, &done.Fixed
		memory.Note(done.Slow)
		// The run before this one wrote its own.
		r.timing, r.cpuProfile, r.memProfile, r.trace = false, "", "", ""
	}
	if r.dir, err = os.Getwd(); err != nil {
		return 0, err
	}
	if err := r.check(r.dir); err != nil {
		return 0, err
	}
	if r.lookup, err = configs(r.config); err != nil {
		return 0, err
	}
	// In the order of the outcome, each once.
	slices.Sort(r.only)
	r.only = slices.Compact(r.only)
	scope := wholeModule(r.dir, r.args)
	if code, failed := lintWithGoRules(r.lookup, engine.FirstDir(r.dir, scope), "run", r.line, r.stderr); failed {
		return code, nil
	}
	stop, err := r.profile()
	if err != nil {
		return 0, err
	}
	defer stop()
	var cacheDir string
	if !r.noCache {
		cacheDir = cache.DefaultDir()
	}
	if cacheDir != "" {
		// Not in a process that golyze leaves behind, which could outlive
		// the directory it works in, as in a test or a CI job.
		defer func() { cache.Trim(cacheDir, trimBudget(time.Since(r.start))) }()
	}
	var log io.Writer
	if r.verbose {
		log = r.stderr
	}
	r.options = engine.Options{Dir: r.dir, Patterns: r.args, Named: r.args, Workspace: r.workspace, Config: r.lookup.Every(), Configs: r.lookup, Procs: r.procs, Log: log, Warn: r.stderr, Timing: r.timing, Progress: true, Labels: r.cpuProfile != "", CacheDir: cacheDir, Fixes: r.fixes.on(), Golyzes: &golyzes{stderr: r.stderr}, Rules: r.only, Absent: changed.NewLeftOutFiles()}
	if r.fixes.on() {
		r.options.Warn = &onceWriter{w: r.stderr, seen: map[string]bool{}}
	}
	if r.left {
		r.options.Warn = io.Discard // the runs before have written it
	}
	if ok, err := r.lint(scope); !ok || err != nil {
		return 2, err
	}
	if r.fixes.on() && !r.left {
		if reported, code, err := r.fix(); reported || err != nil {
			return code, err
		}
	}
	return r.write()
}

// profile starts the profiles that the flags ask for. stop writes them, and what the rules
// cost.
func (r *running) profile() (stop func(), err error) {
	var ends []func()
	stop = func() {
		for _, end := range slices.Backward(ends) {
			end()
		}
	}
	defer func() {
		if err != nil {
			stop()
		}
	}()
	if r.cpuProfile != "" || r.timing {
		end, err := startCPUProfile(r.cpuProfile)
		if err != nil {
			return nil, err
		}
		ends = append(ends, func() {
			profile := end()
			if !r.timing || r.res == nil {
				return
			}
			if err := r.res.Times.Write(r.stderr, profile, r.verbose); err != nil {
				printError(r.stderr, fmt.Errorf("-timing: %w", err))
			}
		})
	}
	if r.memProfile != "" {
		ends = append(ends, func() {
			f, err := os.Create(r.memProfile)
			if err == nil {
				_ = pprof.Lookup("allocs").WriteTo(f, 0)
				_ = f.Close()
			}
		})
	}
	if r.trace != "" {
		f, err := os.Create(r.trace)
		if err != nil {
			return nil, err
		}
		ends = append(ends, func() { _ = f.Close() })
		if err := trace.Start(f); err != nil {
			return nil, err
		}
		ends = append(ends, trace.Stop)
	}
	return stop, nil
}

// lint sets res, and cmp with --new. ok is false when it has printed what is wrong.
func (r *running) lint(scope []string) (ok bool, err error) {
	r.options.Fewer = !r.fixes.on() && !r.left && r.format == "text" && r.only == nil && coversRecord(r.options, scope)
	if r.since.set {
		if r.cmp, err = runChanged(r.options, r.since, r.format == "json"); err == nil {
			r.res = r.cmp.result()
		}
		err = inBuildOfTargets(err, r.options, []string{"run"}, r.flags, r.args)
	} else {
		r.options.Patterns, r.options.Baseline, r.options.Listed = scope, true, r.fixes.recorded && !r.left
		r.res, err = engine.Run(r.options)
	}
	if err != nil {
		if matchesNoneHere(err, r.dir) {
			err = noModuleHere(err, r.dir, r.flags)
		}
		err = inModulesBelow(err, r.dir, r.flags, r.args)
		return false, err
	}
	if !r.timing && !r.left {
		if err := r.res.Times.WriteLong(r.stderr); err != nil {
			printError(r.stderr, err)
		}
	}
	addFoundLevels(r.only, r.res)
	if wrong := checkRules(r.lookup, r.dir, r.only, r.res, r.stderr); len(wrong) > 0 {
		for _, err := range wrong {
			printError(r.stderr, err)
		}
		return false, nil
	}
	if r.only != nil {
		r.res.NotNeeded = slices.DeleteFunc(slices.Clone(r.res.NotNeeded), func(n report.NotNeeded) bool { return !slices.Contains(r.only, n.Rule) })
	}
	return true, nil
}

// fix fixes what lint found. reported: another golyze has linted the fixed files, and code
// is its exit code.
func (r *running) fix() (reported bool, code int, err error) {
	f := &fixing{flags: r.fixes, config: r.config, options: r.options, hidden: r.res.InBaseline > 0 && !r.fixes.recorded, start: r.start, warn: r.options.Warn}
	var found, recorded []report.Issue
	if r.fixes.recorded {
		recorded = r.res.Hidden
	}
	if r.files, found, err = f.apply(slices.Concat(r.res.Issues, recorded), r.cmp, r.stderr); err != nil {
		return false, 0, err
	}
	if !r.fixes.diff && len(r.files) > 0 {
		code, err := reportFixed(r.invocation, found)
		if err != nil {
			return false, 0, fmt.Errorf("%d files were fixed, but the findings that are left are not known: %w", len(r.files), err)
		}
		// It has ended with its own outcome.
		r.last = nil
		memory.Said()
		return true, code, nil
	}
	r.fixed = &found
	return false, 0, nil
}

// write writes what the run found.
func (r *running) write() (code int, err error) {
	for _, e := range r.res.Errors {
		printError(r.stderr, e)
	}
	rel := relativeTo(r.dir)
	out := report.Outcome{Result: report.Pass, Packages: r.res.Checked, Incomplete: len(r.res.Errors) > 0, Rules: r.only}
	for _, id := range r.only {
		if level, linted := r.res.RuleLevels[id]; linted && level == config.Shadow {
			out.Shadow = append(out.Shadow, id)
		}
	}
	fixing := r.fixes.on() || r.left
	updates := &updateCommands{ranWith: newRanWith(r.dir, r.config, r.res.Tags), targets: r.args, rules: r.only, c: r.cmp}
	var renamed map[string][]string
	if !fixing {
		renamed = renamedFiles(r.res)
		for _, g := range r.res.OfBaseline.Renamed {
			r.res.Issues[g.Issue].AddNote(g.Hint(updates.in(g.Module).command(renamed[g.Module])))
		}
	}
	var shown []report.Issue
	for _, is := range r.res.Issues {
		switch is.Level {
		case "shadow":
			if !r.asJSON() {
				continue
			}
		case "error":
			out.Errors++
		default:
			out.Warnings++
		}
		shown = append(shown, is)
	}
	switch {
	case out.Incomplete:
		code, out.Result = 2, report.Error
	case out.Errors > 0 || r.denyWarnings && out.Warnings > 0:
		code, out.Result = 1, report.Fail
	}
	extra := report.Extra{InBaseline: r.res.InBaseline, NotNeeded: r.res.NotNeeded, Rel: rel}
	if r.cmp != nil {
		r.cmp.describeRaisedGo(updates)
		if !r.fixes.diff { // which shows no findings
			r.cmp.describeIntoBuild(updates)
			r.cmp.describeUnrecorded(updates)
			r.cmp.unedited = r.cmp.findUnedited(updates)
		}
		extra.Changes = r.cmp.changes(rel)
	}
	out.NotLinted, out.NotAnalyzed = r.res.NotLinted, report.NotAnalyzed(r.res.Unanalyzed)
	if out.Packages == 0 {
		out.NothingToLint = r.res.Unlinted
	}
	if !r.fixes.diff {
		noteLeftOut(shown, r.res.Tags, shownFrom(r.dir), tagsForRun(r.res, shownFrom(r.dir)))
		shown, out.NotShown = report.Limit(shown, r.maxDiag)
		// The json format lists all that was fixed.
		extra.Fixed = r.fixed
	}
	switch {
	case r.fixes.diff:
		if err := writeDiff(r.stdout, r.stderr, r.files, r.dir, len(r.args) > 0); err != nil {
			return 0, err
		}
	case r.asJSON():
	default:
		if r.fixed != nil {
			report.WriteFixedText(r.stdout, *r.fixed, rel, r.maxDiag)
		}
		report.WriteText(r.stdout, shown, rel)
	}
	if r.cmp != nil {
		for _, e := range r.cmp.before {
			fmt.Fprintf(r.stderr, "golyze: at %s: %s\n", r.cmp.reference.Name, printableLines(e, "  "))
		}
	}
	// What follows the findings in the text format does not break a diff
	// or a JSON report.
	notes := r.stdout
	if r.fixes.diff || r.asJSON() {
		notes = r.stderr
	}
	if r.cmp != nil {
		if r.asJSON() {
			r.cmp.writeUnchanged(r.stderr)
		} else {
			r.cmp.writeText(notes, rel, updates.ranWith)
		}
	}
	if !r.fixes.diff {
		r.writeRecordLeftOut(notes)
	}
	writeNotNeeded(r.stderr, r.res.NotNeeded, rel)
	writeUnusedConfigs(r.stderr, r.lookup, r.res, rel)
	if (r.cmp == nil || r.fixes.safe) && !r.asJSON() && !r.fixes.diff {
		fmt.Fprint(r.stdout, r.fixes.more(r.res.Issues, r.res.Safe))
	}
	// A diff shows no findings.
	if r.cmp != nil && !r.fixes.diff {
		// Only the log says when it fails: the result does not depend on it.
		if err := noteOutcomes(r.options, r.config, r.cmp, shown, r.start); err != nil && r.verbose {
			printError(r.stderr, fmt.Errorf("the outcomes of findings are not noted: %w", err))
		}
	}
	if r.fixes.recorded && r.fixed != nil && len(*r.fixed) > 0 && !r.fixes.diff && !r.asJSON() {
		fmt.Fprintf(r.stdout, "to take what was fixed out of the record, run: %s\n", updates.ofRun(*r.fixed))
	}
	if len(r.res.OfBaseline.Fewer) > 0 && !fixing && !out.Incomplete {
		writeFewer(r.stdout, r.res.OfBaseline, updates, renamed, false)
	}
	memory.Say(r.stderr)
	extra.Outcome = out
	r.last = func() error {
		if r.asJSON() {
			return report.WriteJSON(r.stdout, shown, extra)
		}
		fmt.Fprintln(r.stdout, out.Line(extra, rel))
		return nil
	}
	return code, nil
}

// addFoundLevels raises res.RuleLevels of the rules of --rules whose level is
// lower than that of its findings.
func addFoundLevels(rules []string, res *engine.Result) {
	levels := maps.Clone(res.RuleLevels)
	for _, id := range rules {
		level, linted := levels[id]
		if !linted {
			continue
		}
		for _, is := range res.Issues {
			if is.Rule != id {
				continue
			}
			for l := config.Shadow; l <= config.Error; l++ {
				if is.Level == l.String() {
					level = max(level, l)
				}
			}
		}
		levels[id] = level
	}
	res.RuleLevels = levels
}

// writeUnusedConfigs says which configuration files have no effect that their
// author may take a passing run for: one that is not read because of its name,
// one that turns no rule on, and one with globs that match no file.
func writeUnusedConfigs(w io.Writer, lookup *config.Lookup, res *engine.Result, rel func(string) string) {
	writeMisnamed(w, lookup, packageDirs(res), rel)
	var paths []string
	for _, in := range res.ModuleConfigs {
		paths = append(paths, in...)
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	for _, path := range paths {
		// The run has read it, so there is no error left to report.
		if c, err := lookup.File(path); err == nil && path != "" && len(c.Enabled()) == 0 {
			fmt.Fprintf(w, "golyze: %s turns on no rule: for the default ones, add extends: [golyze:recommended]\n", escape.Text(rel(path)))
		}
	}
	writeUnmatched(w, lookup.Unmatched(paths, packageDirs(res)), rel)
}

// writeUnmatched names the globs that match no file, in one line for each file that
// they are written in.
func writeUnmatched(w io.Writer, globs []config.Unmatched, rel func(string) string) {
	const limit = 3
	for len(globs) > 0 {
		first := globs[0]
		n := slices.IndexFunc(globs, func(g config.Unmatched) bool { return g.Source != first.Source })
		if n < 0 {
			n = len(globs)
		}
		file := escape.Text(rel(first.Source))
		fmt.Fprintf(w, "golyze: %s:%d: the glob \"%s\" matches no file that golyze lints: ", file, first.Line, escape.Text(first.Pattern))
		if first.Anywhere != "" {
			fmt.Fprintf(w, "it is relative to the directory of %s, so write \"%s\", or \"%s\" to match in every directory", file, escape.Text(first.Write), escape.Text(first.Anywhere))
		} else {
			fmt.Fprintf(w, "it is only about files below the directory of %s, unless it starts with ../, as in \"%s\"", file, escape.Text(first.Write))
		}
		var more []string
		for _, g := range globs[1:min(n, 1+limit)] {
			more = append(more, fmt.Sprintf("\"%s\" (line %d)", escape.Text(g.Pattern), g.Line))
		}
		if left := n - 1 - len(more); left > 0 {
			more = append(more, fmt.Sprintf("and %d more", left))
		}
		if len(more) > 0 {
			fmt.Fprintf(w, ". The same holds for %s", strings.Join(more, ", "))
		}
		fmt.Fprintln(w)
		globs = globs[n:]
	}
}

// writeMisnamed names the files in the directories and above them that are not read
// because of their name.
func writeMisnamed(w io.Writer, lookup *config.Lookup, dirs []string, rel func(string) string) {
	for _, path := range lookup.Misnamed(dirs) {
		fmt.Fprintf(w, "golyze: %s\n", notRead(escape.Text(rel(path))))
	}
}

// notRead says what to do with a configuration file that has another name.
func notRead(path string) string {
	return fmt.Sprintf("%s is not read: rename it to %s", path, config.FileName)
}

// checkRules returns why each rule of --rules that cannot report anything
// cannot: the flag turns no rule on. When no file is linted, only an ID that no
// configuration can mean is a mistake.
func checkRules(lookup *config.Lookup, dir string, rules []string, res *engine.Result, stderr io.Writer) []error {
	var out []error
	var cfgs []*config.Config
	for _, id := range rules {
		level, linted := res.RuleLevels[id]
		if level > config.Off || !linted && strings.HasPrefix(id, "local/") {
			continue
		}
		if cfgs == nil {
			// As for golyze run, the engine reports one that cannot be read.
			start, _ := lookup.In(dir)
			cfgs = configsOf(lookup, start, res)
		}
		switch err := knownRule(cfgs, id, res, stderr); {
		case err != nil:
			out = append(out, fmt.Errorf("--rules: %w", err))
		case linted:
			out = append(out, fmt.Errorf("--rules: %s is off for every linted file, and --rules turns no rule on", id))
		}
	}
	return out
}

// writeFailed ends the output of a run that stopped before its result.
func writeFailed(w io.Writer, asJSON bool) {
	out := report.Outcome{Result: report.Error, Incomplete: true}
	if !asJSON {
		fmt.Fprintln(w, out.Line(report.Extra{}, nil))
		return
	}
	// The write can be what failed, and the exit code tells it either way.
	_ = report.WriteJSON(w, nil, report.Extra{Outcome: out})
}

// trimBudget is how long a run that took so long may go on to remove old cache
// entries. The targets are 0.1s for a run without changes and 0.3s after an
// edit; a longer run also adds more entries.
func trimBudget(run time.Duration) time.Duration {
	if run < 300*time.Millisecond {
		return 10 * time.Millisecond
	}
	return run / 10
}

var relativeTo = engine.RelativeTo

// shownFrom is relativeTo for text that golyze prints.
func shownFrom(dir string) func(string) string {
	rel := relativeTo(dir)
	return func(p string) string { return escape.Text(rel(p)) }
}
