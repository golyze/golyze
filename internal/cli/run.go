package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"runtime/trace"
	"slices"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

var runCommand = command{
	name:    "run",
	usage:   "golyze run [flags] [packages or files]",
	maxArgs: anyArgs,
	setup:   setupRun,
}

func setupRun(fs *flag.FlagSet) runFunc {
	verbose := fs.Bool("v", false, "print phase timings to stderr")
	timing := fs.Bool("timing", false, "print what each rule costs to stderr; with -v, every rule")
	procs := fs.Int("j", 0, "parallelism (0: GOMAXPROCS)")
	cfgPath := fs.String("config", "", "use this configuration for every file")
	format := fs.String("format", "", "output format: text, agent, json")
	maxDiag := fs.Int("max-diagnostics", 20, "cap for the agent format (0: no cap)")
	cpuProfile := fs.String("cpuprofile", "", "write a CPU profile to this file")
	traceFile := fs.String("trace", "", "write an execution trace to this file")
	memProfile := fs.String("memprofile", "", "write an allocation profile to this file")
	noCache := fs.Bool("no-cache", false, "neither read nor write results in the cache")
	denyWarnings := fs.Bool("deny-warnings", false, "exit with 1 for findings at warn too")
	var since changedFlag
	fs.Var(&since, "changed", "report only what was added since the merge base with the default branch, or since --changed=`REV`")
	var fixes fixFlags
	fixes.declare(fs)
	return func(inv invocation) int {
		start := time.Now()
		stdout, stderr := inv.stdout, inv.stderr
		if !slices.Contains([]string{"", "text", "agent", "json"}, *format) {
			fmt.Fprintf(stderr, "golyze: unknown format %q\n", *format)
			return 2
		}
		if err := fixes.check(); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		dir, err := os.Getwd()
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
		lookup, err := configs(*cfgPath)
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		if code, failed := lintWithGoRules(lookup, engine.FirstDir(dir, inv.args), "run", inv.line, stderr); failed {
			return code
		}
		var times *engine.Times
		analyzed := false
		if *cpuProfile != "" || *timing {
			stop, err := startCPUProfile(*cpuProfile)
			if err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
				return 2
			}
			defer func() {
				profile := stop()
				if !*timing || !analyzed {
					return
				}
				if err := times.Write(stderr, profile, *verbose); err != nil {
					fmt.Fprintln(stderr, "golyze: -timing:", err)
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
				fmt.Fprintln(stderr, "golyze:", err)
				return 2
			}
			defer func() { _ = f.Close() }()
			if err := trace.Start(f); err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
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
		o := engine.Options{Dir: dir, Patterns: inv.args, Config: lookup.Every(), Configs: lookup, Procs: *procs, Log: log, Warn: stderr, Timing: *timing, Labels: *cpuProfile != "", CacheDir: cacheDir, HonorForeign: honorForeign, Fixes: fixes.diff, Golyzes: &golyzes{stderr: stderr}}
		var res *engine.Result
		var cmp *comparison
		if since.set {
			if cmp, err = runChanged(o, since); err == nil {
				res = &engine.Result{Issues: cmp.added, Errors: cmp.errors, Times: cmp.times, InBaseline: cmp.inBaseline, NotNeeded: cmp.notNeeded}
			}
		} else {
			o.Baseline = true
			res, err = engine.Run(o)
		}
		var ce *engine.ConfigError
		var ue *engine.UsageError
		var re *changed.ReferenceError
		switch {
		case errors.As(err, &ce), errors.As(err, &ue), errors.As(err, &re):
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		case err != nil:
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
		times, analyzed = res.Times, true
		for _, e := range res.Errors {
			fmt.Fprintln(stderr, "golyze:", e)
		}
		rel := relativeTo(dir)
		f := *format
		if f == "" {
			f = "text"
			if agentDetected() {
				f = "agent"
			}
		}
		var shown []report.Issue
		failed := false
		for _, is := range res.Issues {
			if is.Level == "shadow" && f != "json" {
				continue
			}
			if is.Level == "error" || *denyWarnings && is.Level == "warn" {
				failed = true
			}
			shown = append(shown, is)
		}
		summary := stdout
		switch {
		case fixes.diff:
			if err := fixes.writeDiff(stdout, stderr, res.Issues, dir); err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
				return 3
			}
			summary = stderr
		case f == "json":
			var changes *report.Changes
			if cmp != nil {
				changes = cmp.changes()
			}
			if err := report.WriteJSON(stdout, shown, changes, res.InBaseline, res.NotNeeded...); err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
				return 3
			}
		case f == "agent":
			report.WriteAgent(stdout, shown, rel, *maxDiag)
		case f == "text":
			report.WriteText(stdout, shown, rel)
		}
		if cmp != nil {
			for _, e := range cmp.before {
				fmt.Fprintf(stderr, "golyze: at %s: %s\n", cmp.reference.Name, e)
			}
			if fixes.diff || f != "json" {
				writeMoves(summary, cmp.moves, dir)
				cmp.writeText(summary, rel)
			} else {
				writeMoves(stderr, cmp.moves, dir)
			}
		}
		if cmp == nil {
			if fixes.diff || f != "json" {
				writeMoves(summary, res.Moves, dir)
				writeInBaseline(summary, counted(shown), res.InBaseline)
			} else {
				writeMoves(stderr, res.Moves, dir)
			}
		}
		writeNotNeeded(stderr, res.NotNeeded, rel)
		if len(res.Errors) > 0 {
			return 3
		}
		if failed {
			return 1
		}
		return 0
	}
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

// agentVariables are the variables coding agents set, as Oxlint reads them.
var agentVariables = []string{"CLAUDECODE", "AI_AGENT", "CODEX_SANDBOX", "CURSOR_AGENT", "GEMINI_CLI"}

func agentDetected() bool {
	for _, k := range agentVariables {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}
