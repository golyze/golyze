package cli

import (
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

var runCommand = command{
	name:    "run",
	usage:   "golyze run [flags] [paths, such as a.go, internal/db or internal/...]",
	about:   "Lint. Without paths, ./...",
	maxArgs: anyArgs,
	setup:   setupRun,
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
			// The run before this one wrote its own.
			*timing, *cpuProfile, *memProfile, *traceFile = false, "", "", ""
		}
		if !slices.Contains([]string{"text", "json"}, *format) {
			fmt.Fprintf(stderr, "golyze: unknown format %q\n", *format)
			return 2
		}
		if err := fixes.check(*cfgPath); err != nil {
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
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(dir, inv.args), "run", inv.line, stderr); failed {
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
		if honorForeign {
			fmt.Fprintln(stderr, "golyze:", honorsForeign)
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
		o := engine.Options{Dir: dir, Patterns: inv.args, Config: lookup.Every(), Configs: lookup, Procs: *procs, Log: log, Warn: stderr, Timing: *timing, Labels: *cpuProfile != "", CacheDir: cacheDir, HonorForeign: honorForeign, Fixes: fixes.on(), Golyzes: &golyzes{stderr: stderr}, Rules: only}
		if fixes.on() {
			o.Warn = &onceWriter{w: stderr, seen: map[string]bool{}}
		}
		if after != nil {
			o.Warn = io.Discard // the runs before have written it
		}
		warn := o.Warn
		var res *engine.Result
		var cmp *comparison
		if since.set {
			if cmp, err = runChanged(o, since, *format == "json"); err == nil {
				res = &engine.Result{Issues: cmp.added, Errors: cmp.errors, Times: cmp.times, InBaseline: cmp.inBaseline, NotNeeded: cmp.notNeeded, Checked: cmp.packages, Unanalyzed: cmp.unanalyzed, Unlinted: cmp.unlinted, RuleLevels: cmp.ruleLevels, Configs: cmp.configs, ModuleConfigs: cmp.moduleConfigs, Packages: cmp.modulePackages}
			}
		} else {
			o.Baseline = true
			res, err = engine.Run(o)
		}
		if err != nil {
			printError(stderr, err)
			return 2
		}
		times, analyzed = res.Times, true
		if err := addModuleLevels(lookup, only, res); err != nil {
			printError(stderr, err)
			return 2
		}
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
			f := &fixing{flags: fixes, config: *cfgPath, options: o, hidden: res.InBaseline > 0, start: start, warn: warn}
			var found []report.Issue
			if files, found, err = f.apply(res.Issues, cmp, stderr); err != nil {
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
			extra.Changes = cmp.changes()
			res.NotLinted = cmp.notLinted
		}
		out.NotLinted, out.NotAnalyzed = res.NotLinted, report.NotAnalyzed(res.Unanalyzed)
		if out.Packages == 0 {
			out.NothingToLint = res.Unlinted
		}
		if !fixes.diff {
			shown, out.NotShown = report.Limit(shown, *maxDiag)
			// The json format lists all that was fixed.
			extra.Fixed = fixed
		}
		switch {
		case fixes.diff:
			if err := writeDiff(stdout, stderr, files, dir); err != nil {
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
			writeMoves(notes, cmp.moves, dir)
			if isJSON {
				cmp.writeUnchanged(stderr)
			} else {
				cmp.writeText(notes, rel)
			}
		} else {
			writeMoves(notes, res.Moves, dir)
		}
		writeNotNeeded(stderr, res.NotNeeded, rel)
		writeUnusedConfigs(stderr, lookup, res, rel)
		if cmp == nil && !isJSON && !fixes.diff {
			fmt.Fprint(stdout, fixes.more(res.Issues, res.Safe))
		}
		// A diff shows no findings. golangci-lint's comments hide some that are there.
		if cmp != nil && !fixes.diff && !honorForeign {
			// Only the log says when it fails: the result does not depend on it.
			if err := noteOutcomes(o, *cfgPath, cmp, shown, start); err != nil && *verbose {
				printError(stderr, fmt.Errorf("the outcomes of findings are not noted: %w", err))
			}
		}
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

// addModuleLevels raises res.RuleLevels of the rules of --rules whose level is
// not that of a file: those about a module's configuration and record have the
// highest one of its configurations and of the record, and any rule has that of
// its findings.
func addModuleLevels(lookup *config.Lookup, rules []string, res *engine.Result) error {
	levels := maps.Clone(res.RuleLevels)
	for _, id := range rules {
		level, linted := levels[id]
		if !linted {
			continue
		}
		if id == linters.WeakenedConfig || id == linters.MissingBaseline {
			for module, paths := range res.ModuleConfigs {
				record, err := baseline.Load(module)
				if err == nil {
					// The records above and below the module, which cover it too.
					err = record.LookAround(res.Packages[module])
				}
				if err != nil {
					return err
				}
				if id == linters.WeakenedConfig {
					level = max(level, record.HighestLevelOf(id))
				} else {
					around, _ := record.LevelAround(id)
					level = max(level, around)
				}
				for _, path := range paths {
					c, err := lookup.File(path)
					if err != nil {
						return err
					}
					level = max(level, c.Rules[id].Level)
				}
			}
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
	return nil
}

// writeUnusedConfigs says which configuration files have no effect that their
// author may take a passing run for: one that is not read because of its name,
// and one that turns no rule on.
func writeUnusedConfigs(w io.Writer, lookup *config.Lookup, res *engine.Result, rel func(string) string) {
	var dirs []string
	for _, in := range res.Packages {
		dirs = append(dirs, in...)
	}
	for _, path := range lookup.Misnamed(dirs) {
		fmt.Fprintf(w, "golyze: %s is not read: rename it to %s\n", printable(rel(path)), config.FileName)
	}
	var paths []string
	for _, in := range res.ModuleConfigs {
		paths = append(paths, in...)
	}
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		// The run has read it, so there is no error left to report.
		if c, err := lookup.File(path); err == nil && path != "" && len(c.Enabled()) == 0 {
			fmt.Fprintf(w, "golyze: %s turns on no rule: for the default ones, add extends: [golyze:recommended]\n", printable(rel(path)))
		}
	}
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

// relativeTo shortens the paths below dir.
func relativeTo(dir string) func(string) string {
	return func(p string) string {
		if r, err := filepath.Rel(dir, p); err == nil && !filepath.IsAbs(r) && len(r) < len(p) {
			return r
		}
		return p
	}
}
