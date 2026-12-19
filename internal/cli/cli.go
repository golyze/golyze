// Package cli implements golt's command line.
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

	"github.com/wadackel/golt/internal/cache"
	"github.com/wadackel/golt/internal/config"
	"github.com/wadackel/golt/internal/engine"
	"github.com/wadackel/golt/internal/linters"
	"github.com/wadackel/golt/internal/report"
	"github.com/wadackel/golt/internal/stdfacts"
)

const version = "0.0.0-poc"

// Main runs golt and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: golt <command>\n\ncommands: run, rules, version")
		return 2
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, "golt", version)
		return 0
	case "run":
		return run(args[1:], stdout, stderr)
	case "rules":
		return rules(stdout)
	case "internal-stdfacts":
		return genStdFacts(args[1:], stderr)
	case "check", "lint":
		fmt.Fprintf(stderr, "golt: there is no %q command; use `golt run` to lint\n", args[0])
		return 2
	default:
		fmt.Fprintf(stderr, "golt: unknown command %q; use `golt run` to lint\n", args[0])
		return 2
	}
}

func rules(stdout io.Writer) int {
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			def := ""
			if c.Default {
				def = " (default)"
			}
			fmt.Fprintf(stdout, "%s%s\t%s\n", c.ID(), def, c.Doc)
		}
	}
	return 0
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	verbose := fs.Bool("v", false, "print phase timings to stderr")
	timing := fs.Bool("timing", false, "with -v, print time per analyzer")
	procs := fs.Int("j", 0, "parallelism (0: GOMAXPROCS)")
	cfgPath := fs.String("config", "", "use this configuration for every file")
	format := fs.String("format", "", "output format: text, agent, json")
	maxDiag := fs.Int("max-diagnostics", 20, "cap for the agent format (0: no cap)")
	cpuProfile := fs.String("cpuprofile", "", "write a CPU profile to this file")
	traceFile := fs.String("trace", "", "write an execution trace to this file")
	memProfile := fs.String("memprofile", "", "write an allocation profile to this file")
	noCache := fs.Bool("no-cache", false, "neither read nor write the cache")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *cpuProfile != "" {
		f, err := os.Create(*cpuProfile)
		if err != nil {
			fmt.Fprintln(stderr, "golt:", err)
			return 2
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintln(stderr, "golt:", err)
			return 2
		}
		defer pprof.StopCPUProfile()
	}
	if *memProfile != "" {
		defer func() {
			f, err := os.Create(*memProfile)
			if err == nil {
				_ = pprof.Lookup("allocs").WriteTo(f, 0)
				f.Close()
			}
		}()
	}
	if *traceFile != "" {
		f, err := os.Create(*traceFile)
		if err != nil {
			fmt.Fprintln(stderr, "golt:", err)
			return 2
		}
		defer f.Close()
		if err := trace.Start(f); err != nil {
			fmt.Fprintln(stderr, "golt:", err)
			return 2
		}
		defer trace.Stop()
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	var cfg *config.Config
	switch p := *cfgPath; {
	case p != "":
		cfg, err = config.Load(p, engine.Presets)
	case config.Find(dir) != "":
		cfg, err = config.Load(config.Find(dir), engine.Presets)
	default:
		cfg, err = config.Default(dir, engine.Presets)
	}
	if err != nil {
		fmt.Fprintln(stderr, "golt:", err)
		return 2
	}
	var log io.Writer
	if *verbose {
		log = stderr
	}
	cacheDir := cache.DefaultDir()
	if *noCache {
		cacheDir = ""
	}
	res, err := engine.Run(engine.Options{Dir: dir, Patterns: fs.Args(), Config: cfg, Procs: *procs, Log: log, Timing: *timing, CacheDir: cacheDir})
	var ce *engine.ConfigError
	switch {
	case errors.As(err, &ce):
		fmt.Fprintln(stderr, "golt:", err)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	for _, e := range res.Errors {
		fmt.Fprintln(stderr, "golt:", e)
	}
	rel := func(p string) string {
		if r, err := filepath.Rel(dir, p); err == nil && !filepath.IsAbs(r) && len(r) < len(p) {
			return r
		}
		return p
	}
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
		if is.Level == "error" {
			failed = true
		}
		shown = append(shown, is)
	}
	switch f {
	case "json":
		if err := report.WriteJSON(stdout, shown); err != nil {
			fmt.Fprintln(stderr, "golt:", err)
			return 3
		}
	case "agent":
		report.WriteAgent(stdout, shown, rel, *maxDiag)
	case "text":
		report.WriteText(stdout, shown, rel)
	default:
		fmt.Fprintf(stderr, "golt: unknown format %q\n", f)
		return 2
	}
	if len(res.Errors) > 0 {
		return 3
	}
	if failed {
		return 1
	}
	return 0
}

// agentDetected reads the variables coding agents set, as Oxlint does.
func agentDetected() bool {
	for _, k := range []string{"CLAUDECODE", "AI_AGENT", "CODEX_SANDBOX", "CURSOR_AGENT", "GEMINI_CLI"} {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// genStdFacts writes the standard library facts bundle for the current go
// environment into dir, for `just stdfacts`.
func genStdFacts(args []string, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: golt internal-stdfacts <dir>")
		return 2
	}
	b, err := engine.StdFacts(".")
	if err != nil {
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	path := filepath.Join(args[0], b.Key+".gob.gz")
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	if err := stdfacts.Write(f, b); err != nil {
		f.Close()
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	if err := f.Close(); err != nil {
		fmt.Fprintln(stderr, "golt:", err)
		return 3
	}
	fmt.Fprintf(stderr, "golt: wrote %s (%d packages)\n", path, len(b.Packages))
	return 0
}
