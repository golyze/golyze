// Package cli implements golyze's command line.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/pprof"
	"runtime/trace"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/engine"
	"github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/migrate"
	"github.com/wadackel/golyze/internal/pattern"
	"github.com/wadackel/golyze/internal/report"
	"github.com/wadackel/golyze/internal/stdfacts"
	"github.com/wadackel/golyze/internal/typediff"
	"github.com/wadackel/golyze/internal/worker"
)

const version = "0.0.0-poc"

// Main runs golyze and returns the exit code.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: golyze <command>\n\ncommands: run, rules, version")
		return 2
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, "golyze", version)
		return 0
	case "run":
		return run(args[1:], stdout, stderr)
	case "rules":
		return rules(stdout)
	case "rule":
		return rule(args[1:], stdout, stderr)
	case "migrate":
		return migrateCmd(args[1:], stdout, stderr)
	case "internal-stdfacts":
		return genStdFacts(args[1:], stderr)
	case "internal-typediff":
		return typeDiff(args[1:], stdout, stderr)
	case "check", "lint":
		fmt.Fprintf(stderr, "golyze: there is no %q command; use `golyze run` to lint\n", args[0])
		return 2
	default:
		fmt.Fprintf(stderr, "golyze: unknown command %q; use `golyze run` to lint\n", args[0])
		return 2
	}
}

// rule is `golyze rule test [rule.yaml...]`, which runs the examples of the
// given rules or of every rule visible from the configuration, and `golyze
// rule try <rule.yaml> <file.go>`, which prints what a rule reports on a
// file, for writing a rule in a loop.
func rule(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: golyze rule test [rule.yaml...] | golyze rule try <rule.yaml> <file.go>")
		return 2
	}
	switch args[0] {
	case "test":
		var rs []*pattern.Rule
		if len(args) > 1 {
			for _, f := range args[1:] {
				r, err := pattern.LoadFile(f)
				if err != nil {
					fmt.Fprintln(stderr, "golyze:", err)
					return 2
				}
				rs = append(rs, r)
			}
		} else {
			dir, _ := os.Getwd()
			cfg, err := loadConfig("", dir)
			if err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
				return 2
			}
			if rs, err = pattern.Load(cfg.RuleDirs); err != nil {
				fmt.Fprintln(stderr, "golyze:", err)
				return 2
			}
		}
		if len(rs) == 0 {
			fmt.Fprintln(stderr, "golyze: no rules to test")
			return 2
		}
		failed := 0
		for _, r := range rs {
			errs := r.Test()
			for _, err := range errs {
				fmt.Fprintln(stdout, "FAIL", err)
			}
			if len(errs) > 0 {
				failed++
				continue
			}
			fmt.Fprintf(stdout, "ok   local/%s (%d invalid, %d valid)\n", r.Name, len(r.Invalid), len(r.Valid))
		}
		if failed > 0 {
			return 1
		}
		return 0
	case "try":
		if len(args) != 3 {
			fmt.Fprintln(stderr, "usage: golyze rule try <rule.yaml> <file.go>")
			return 2
		}
		r, err := pattern.LoadFile(args[1])
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		src, err := os.ReadFile(args[2])
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		opts, err := r.Resolve(nil)
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		msgs, err := r.Run(string(src), opts)
		if err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		for _, m := range msgs {
			fmt.Fprintln(stdout, m)
		}
		if len(msgs) > 0 {
			return 1
		}
		return 0
	}
	fmt.Fprintf(stderr, "golyze: unknown rule command %q\n", args[0])
	return 2
}

// runWithGoRules runs the golyze built with the repository's Go rules in
// place of this one, when the configuration enables any.
func runWithGoRules(cfg *config.Config, args []string, stdout, stderr io.Writer) (int, bool) {
	dirs, err := engine.GoRuleDirs(cfg)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2, true
	}
	if len(dirs) == 0 {
		return 0, false
	}
	cacheDir := cache.DefaultDir()
	if cacheDir == "" {
		cacheDir = filepath.Join(os.TempDir(), "golyze")
	}
	exe, _ := os.Executable()
	id := exe
	if fi, err := os.Stat(exe); err == nil {
		id = fmt.Sprintf("%s %d %d", exe, fi.Size(), fi.ModTime().UnixNano())
	}
	bin, err := worker.Build(worker.Options{CacheDir: cacheDir, RuleDirs: dirs, SourceDir: engine.SourceDir(), BuildID: id})
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2, true
	}
	cmd := exec.Command(bin, append([]string{"run"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	if os.Getenv("GOLYZE_EXP_RULECACHE") != "" {
		cmd.Env = append(os.Environ(), "GOLYZE_EXP_BASE="+id, "GOLYZE_EXP_PKGS="+filepath.Join(filepath.Dir(bin), "pkgs.json"))
	}
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), true
		}
		fmt.Fprintln(stderr, "golyze:", err)
		return 3, true
	}
	return 0, true
}

// typeDiff is the hidden `golyze internal-typediff [patterns]`: it
// type-checks every package from source and compares the exported API with
// the compiler's export data (see internal/typediff).
func typeDiff(args []string, stdout, stderr io.Writer) int {
	dir, _ := os.Getwd()
	if len(args) == 0 {
		args = []string{"./..."}
	}
	res, err := typediff.Run(typediff.Options{Dir: dir, Patterns: args})
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(res); err != nil {
		return 3
	}
	if len(res.TypeErrors)+len(res.APIDiffs) > 0 {
		return 1
	}
	return 0
}

// migrateCmd is `golyze migrate golangci-lint [-config .golangci.yml]
// [-o golyze.yaml]`: it writes golyze.yaml (stdout with -o -) and prints what
// it did not convert.
func migrateCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "golangci-lint" {
		fmt.Fprintln(stderr, "usage: golyze migrate golangci-lint [-config .golangci.yml] [-o golyze.yaml]")
		return 2
	}
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	in := fs.String("config", ".golangci.yml", "golangci-lint configuration to read")
	out := fs.String("o", "golyze.yaml", "file to write; - for stdout")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	data, err := os.ReadFile(*in)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	g, err := migrate.Parse(data)
	if err == nil {
		var res *migrate.Result
		var o migrate.Options
		if o, err = migrateOptions(*in, *out); err == nil {
			res, err = migrate.Convert(g, o)
		}
		if err == nil {
			if *out == "-" {
				_, err = stdout.Write(res.YAML)
			} else {
				err = os.WriteFile(*out, res.YAML, 0o644)
			}
			for _, line := range res.Report {
				fmt.Fprintln(stderr, "golyze: not converted:", line)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	return 0
}

func migrateOptions(in, out string) (migrate.Options, error) {
	cfgDir, err := filepath.Abs(filepath.Dir(in))
	if err != nil {
		return migrate.Options{}, err
	}
	outDir := "."
	if out != "-" {
		outDir = filepath.Dir(out)
	}
	outDir, err = filepath.Abs(outDir)
	return migrate.Options{ConfigDir: cfgDir, OutDir: outDir}, err
}

func loadConfig(path, dir string) (*config.Config, error) {
	if slimOut() != "" {
		none := func(string) (map[string]config.Rule, error) { return nil, nil }
		if path == "" {
			path = config.Find(dir)
		}
		return config.Load(path, none)
	}
	switch {
	case path != "":
		return config.Load(path, engine.Presets)
	case config.Find(dir) != "":
		return config.Load(config.Find(dir), engine.Presets)
	default:
		return config.Default(dir, engine.Presets)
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
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		defer f.Close()
		if err := pprof.StartCPUProfile(f); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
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
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		defer f.Close()
		if err := trace.Start(f); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
		defer trace.Stop()
	}
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	cfg, err := loadConfig(*cfgPath, dir)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	var mergeSlim func(*engine.Result) error
	if slimOut() != "" {
		keepGoRules(cfg)
	} else if slimOn() && !engine.IsWorker {
		if mergeSlim, err = startSlim(cfg, args, stderr); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 2
		}
	} else if code, delegated := runWithGoRules(cfg, args, stdout, stderr); delegated {
		return code
	}
	var log io.Writer
	if *verbose {
		log = stderr
	}
	cacheDir := cache.DefaultDir()
	if *noCache {
		cacheDir = ""
	}
	res, err := engine.Run(engine.Options{Dir: dir, Patterns: fs.Args(), Config: cfg, Procs: *procs, Log: log, Timing: *timing, Labels: *cpuProfile != "", CacheDir: cacheDir})
	var ce *engine.ConfigError
	switch {
	case errors.As(err, &ce):
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	if p := slimOut(); p != "" {
		if err := writeSlim(p, res); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
		return 0
	}
	if mergeSlim != nil {
		if err := mergeSlim(res); err != nil {
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
	}
	for _, e := range res.Errors {
		fmt.Fprintln(stderr, "golyze:", e)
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
			fmt.Fprintln(stderr, "golyze:", err)
			return 3
		}
	case "agent":
		report.WriteAgent(stdout, shown, rel, *maxDiag)
	case "text":
		report.WriteText(stdout, shown, rel)
	default:
		fmt.Fprintf(stderr, "golyze: unknown format %q\n", f)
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
		fmt.Fprintln(stderr, "usage: golyze internal-stdfacts <dir>")
		return 2
	}
	b, err := engine.StdFacts(".")
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	path := filepath.Join(args[0], b.Key+".gob.gz")
	f, err := os.Create(path)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	if err := stdfacts.Write(f, b); err != nil {
		f.Close()
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	if err := f.Close(); err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	tpath := filepath.Join(args[0], b.Key+".types.gob")
	tf, err := os.Create(tpath)
	if err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	if err := stdfacts.WriteTypes(tf, b.Key, b.Types); err != nil {
		tf.Close()
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	if err := tf.Close(); err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 3
	}
	fmt.Fprintf(stderr, "golyze: wrote %s and %s (%d packages)\n", path, tpath, len(b.Packages))
	return 0
}
