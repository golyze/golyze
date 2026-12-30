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

	"github.com/golyze/golyze/internal/baseline"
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

// setupRunAfter is setupRun for a run that reports what is left after fixes
// were written, which it asks after for. Without it, the run is any other.
func setupRunAfter(fs *flag.FlagSet, after func() (*afterFixes, error)) runFunc {
	verbose := fs.Bool("v", false, "print phase timings to stderr")
	timing := fs.Bool("timing", false, "print what each rule costs to stderr; with -v, every rule")
	procs := fs.Int("j", 0, "parallelism (0: GOMAXPROCS)")
	cfgPath := fs.String("config", "", "use this configuration for every file")
	format := fs.String("format", "text", "output format: text, json")
	maxDiag := fs.Int("max-diagnostics", 0, "list only this many findings (0: all)")
	cpuProfile := fs.String("cpuprofile", "", "write a CPU profile to this file")
	traceFile := fs.String("trace", "", "write an execution trace to this file")
	memProfile := fs.String("memprofile", "", "write an allocation profile to this file")
	noCache := fs.Bool("no-cache", false, "neither read nor write results in the cache")
	denyWarnings := fs.Bool("deny-warnings", false, "exit with 1 for findings at warning too")
	var since newFlag
	// A name in backquotes would be shown as a value after a space.
	fs.Var(&since, "new", "report only what was added since the merge base with the default branch, or since REV with --new=REV")
	var fixes fixFlags
	fixes.declare(fs)
	var only []string
	rulesFlag(fs, &only, "report and fix only what these `rules` find, separated by commas")
	return func(inv invocation) (code int) {
		start := time.Now()
		stdout, stderr := inv.stdout, inv.stderr
		// Deferred first, so that the outcome comes after all that the other
		// deferred calls write.
		last := func() { writeFailed(stdout, *format == "json" && !fixes.diff) }
		defer func() {
			if last != nil {
				last()
			}
		}()
		var fixed *[]report.Issue
		if after != nil {
			done, err := after()
			if err != nil {
				printError(stderr, err)
				return 2
			}
			fixed = &done.Fixed
			memory.Note(done.Slow)
			// The run before this one wrote its own.
			*timing, *cpuProfile, *memProfile, *traceFile = false, "", "", ""
		}
		if !slices.Contains([]string{"text", "json"}, *format) {
			fmt.Fprintf(stderr, "golyze: unknown format %q\n", *format)
			return 2
		}
		if err := fixes.check(*cfgPath, since.set); err != nil {
			printError(stderr, err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			printError(stderr, err)
			return 2
		}
		if err := since.checkNext(dir); err != nil {
			printError(stderr, err)
			return 2
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			printError(stderr, err)
			return 2
		}
		// In the order of the outcome, each once.
		slices.Sort(only)
		only = slices.Compact(only)
		scope := wholeModule(dir, inv.args)
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(dir, scope), "run", inv.line, stderr); failed {
			return code
		}
		var times *engine.Times
		analyzed := false
		if *cpuProfile != "" || *timing {
			stop, err := startCPUProfile(*cpuProfile)
			if err != nil {
				printError(stderr, err)
				return 2
			}
			defer func() {
				profile := stop()
				if !*timing || !analyzed {
					return
				}
				if err := times.Write(stderr, profile, *verbose); err != nil {
					printError(stderr, fmt.Errorf("-timing: %w", err))
				}
			}()
		}
		if *memProfile != "" {
			defer func() {
				f, err := os.Create(*memProfile)
				if err == nil {
					_ = pprof.Lookup("allocs").WriteTo(f, 0)
					_ = f.Close()
				}
			}()
		}
		if *traceFile != "" {
			f, err := os.Create(*traceFile)
			if err != nil {
				printError(stderr, err)
				return 2
			}
			defer func() { _ = f.Close() }()
			if err := trace.Start(f); err != nil {
				printError(stderr, err)
				return 2
			}
			defer trace.Stop()
		}
		var log io.Writer
		if *verbose {
			log = stderr
		}
		cacheDir := cache.DefaultDir()
		if *noCache {
			cacheDir = ""
		}
		if cacheDir != "" {
			// Not in a process that golyze leaves behind, which could outlive
			// the directory it works in, as in a test or a CI job.
			defer func() { cache.Trim(cacheDir, trimBudget(time.Since(start))) }()
		}
		o := engine.Options{Dir: dir, Patterns: inv.args, Named: inv.args, Config: lookup.Every(), Configs: lookup, Procs: *procs, Log: log, Warn: stderr, Timing: *timing, Progress: true, Labels: *cpuProfile != "", CacheDir: cacheDir, Fixes: fixes.on(), Golyzes: &golyzes{stderr: stderr}, Rules: only, Absent: changed.NewLeftOutFiles()}
		if fixes.on() {
			o.Warn = &onceWriter{w: stderr, seen: map[string]bool{}}
		}
		if after != nil {
			o.Warn = io.Discard // the runs before have written it
		}
		warn := o.Warn
		var res *engine.Result
		var cmp *comparison
		o.Fewer = !fixes.on() && after == nil && *format == "text" && only == nil && coversRecord(dir, scope)
		if since.set {
			if cmp, err = runChanged(o, since, *format == "json"); err == nil {
				res = cmp.result()
			}
		} else {
			o.Patterns, o.Baseline, o.Listed = scope, true, fixes.recorded && after == nil
			res, err = engine.Run(o)
		}
		if err != nil {
			if matchesNoneHere(err, dir) {
				err = noModuleHere(err, dir, inv.flags)
			}
			err = inModulesBelow(err, dir, inv.flags, inv.args)
			printError(stderr, err)
			return 2
		}
		times, analyzed = res.Times, true
		if !*timing && after == nil {
			if err := times.WriteLong(stderr); err != nil {
				printError(stderr, err)
			}
		}
		addFoundLevels(only, res)
		if wrong := checkRules(lookup, dir, only, res, stderr); len(wrong) > 0 {
			for _, err := range wrong {
				printError(stderr, err)
			}
			return 2
		}
		if only != nil {
			res.NotNeeded = slices.DeleteFunc(slices.Clone(res.NotNeeded), func(n report.NotNeeded) bool { return !slices.Contains(only, n.Rule) })
		}
		var files []fix.File
		if fixes.on() && after == nil {
			f := &fixing{flags: fixes, config: *cfgPath, options: o, hidden: res.InBaseline > 0 && !fixes.recorded, start: start, warn: warn}
			var found, recorded []report.Issue
			if fixes.recorded {
				recorded = res.Hidden
			}
			if files, found, err = f.apply(slices.Concat(res.Issues, recorded), cmp, stderr); err != nil {
				printError(stderr, err)
				return 2
			}
			if !fixes.diff && len(files) > 0 {
				code, err := reportFixed(inv, found)
				if err != nil {
					printError(stderr, fmt.Errorf("%d files were fixed, but the findings that are left are not known: %w", len(files), err))
					return 2
				}
				// It has ended with its own outcome.
				last = nil
				memory.Said()
				return code
			}
			fixed = &found
		}
		for _, e := range res.Errors {
			printError(stderr, e)
		}
		rel := relativeTo(dir)
		isJSON := *format == "json" && !fixes.diff
		out := report.Outcome{Result: report.Pass, Packages: res.Checked, Incomplete: len(res.Errors) > 0, Rules: only}
		for _, id := range only {
			if level, linted := res.RuleLevels[id]; linted && level == config.Shadow {
				out.Shadow = append(out.Shadow, id)
			}
		}
		fixing := fixes.on() || after != nil
		var updates map[string]string
		if !fixing {
			updates = updatesOfRenamed(res)
			for module := range updates {
				updates[module] += sameScope(dir, module, inv.args, only)
			}
			for _, g := range res.OfBaseline.Renamed {
				res.Issues[g.Issue].AddNote(g.Hint(dir, updates[g.Module]))
			}
		}
		var shown []report.Issue
		for _, is := range res.Issues {
			switch is.Level {
			case "shadow":
				if !isJSON {
					continue
				}
			case "error":
				out.Errors++
			default:
				out.Warnings++
			}
			shown = append(shown, is)
		}
		code = 0
		switch {
		case out.Incomplete:
			code, out.Result = 2, report.Error
		case out.Errors > 0 || *denyWarnings && out.Warnings > 0:
			code, out.Result = 1, report.Fail
		}
		extra := report.Extra{InBaseline: res.InBaseline, NotNeeded: res.NotNeeded, Rel: rel}
		if cmp != nil {
			cmp.describeRaisedGo(dir, *cfgPath)
			if !fixes.diff { // which shows no findings
				cmp.describeIntoBuild(dir, *cfgPath)
				cmp.describeUnrecorded(dir, *cfgPath)
				cmp.unedited = cmp.findUnedited(dir, *cfgPath, since.rev)
			}
			extra.Changes = cmp.changes(rel)
		}
		out.NotLinted, out.NotAnalyzed = res.NotLinted, report.NotAnalyzed(res.Unanalyzed)
		if out.Packages == 0 {
			out.NothingToLint = res.Unlinted
		}
		if !fixes.diff {
			noteLeftOut(shown, res.Tags, shownFrom(dir), tagsForRun(res, shownFrom(dir)))
			shown, out.NotShown = report.Limit(shown, *maxDiag)
			// The json format lists all that was fixed.
			extra.Fixed = fixed
		}
		switch {
		case fixes.diff:
			if err := writeDiff(stdout, stderr, files, dir, len(inv.args) > 0); err != nil {
				printError(stderr, err)
				return 2
			}
		case isJSON:
		default:
			if fixed != nil {
				report.WriteFixedText(stdout, *fixed, rel, *maxDiag)
			}
			report.WriteText(stdout, shown, rel)
		}
		if cmp != nil {
			for _, e := range cmp.before {
				fmt.Fprintf(stderr, "golyze: at %s: %s\n", cmp.reference.Name, printableLines(e, "  "))
			}
		}
		// What follows the findings in the text format does not break a diff
		// or a JSON report.
		notes := stdout
		if fixes.diff || isJSON {
			notes = stderr
		}
		if cmp != nil {
			if isJSON {
				cmp.writeUnchanged(stderr)
			} else {
				cmp.writeText(notes, rel)
			}
		}
		writeNotNeeded(stderr, res.NotNeeded, rel)
		writeUnusedConfigs(stderr, lookup, res, rel)
		if (cmp == nil || fixes.safe) && !isJSON && !fixes.diff {
			fmt.Fprint(stdout, fixes.more(res.Issues, res.Safe))
		}
		// A diff shows no findings.
		if cmp != nil && !fixes.diff {
			// Only the log says when it fails: the result does not depend on it.
			if err := noteOutcomes(o, *cfgPath, cmp, shown, start); err != nil && *verbose {
				printError(stderr, fmt.Errorf("the outcomes of findings are not noted: %w", err))
			}
		}
		if fixes.recorded && fixed != nil && len(*fixed) > 0 && !fixes.diff && !isJSON {
			command := baseline.UpdateCommand
			if len(only) > 0 {
				command += " --rules " + shellArg(strings.Join(only, ","))
			}
			for _, arg := range inv.args {
				command += " " + baseline.ShellQuote(arg)
			}
			fmt.Fprintf(stdout, "to take what was fixed out of the record, run: %s\n", escape.Text(command))
		}
		if len(res.OfBaseline.Fewer) > 0 && !fixing && !out.Incomplete {
			if edits, known := editsBefore(cmp, dir); known {
				writeFewer(stdout, dir, res.OfBaseline.Fewer, edits, updates)
			}
		}
		memory.Say(stderr)
		extra.Outcome = out
		last = func() {
			if !isJSON {
				fmt.Fprintln(stdout, out.Line(extra, rel))
			} else if err := report.WriteJSON(stdout, shown, extra); err != nil {
				printError(stderr, err)
				code = 2
			}
		}
		return code
	}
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
