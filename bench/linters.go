package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// linter knows how to invoke one compared tool with a given configuration.
type linter struct {
	name string
	bin  string
}

func isGolyze(t linter) bool { return t.name == "golyze" || t.name == "golyze-base" }

type runOpts struct {
	golyze  string // path to a .golyze.yaml, whose rules every tool runs
	procs   int    // 0 leaves the tool's default
	cache   string // tool cache directory
	gocache string
	log     bool // have golyze log what it takes from its cache and why not
}

const (
	goVetTool       = "go-vet"      // go vet as the pinned Go release has it
	staticcheckTool = "staticcheck" // the released staticcheck
	vetTool         = "vettool"     // bench/vettool, which go vet runs
	compareTool     = "compare"     // internal/upstream/compare, which prints golyze's findings
)

func (l linter) command(c *Corpus, w Workdir, r Repo, o runOpts) (command, error) {
	extra := map[string]string{"GOCACHE": o.gocache, "GOPROXY": "off"}
	var args []string
	switch l.name {
	case "golyze", "golyze-base":
		extra["GOLYZE_CACHE"] = o.cache
		args = []string{l.bin, "run", "--format", "json", "--config", o.golyze}
		if o.log {
			extra["GOLYZE_DEBUG_CACHE"] = "1"
			args = append(args, "-v")
		}
	case goVetTool:
		// go vet keeps its results in the Go build cache, next to the compiled
		// dependencies. A flag that changes no finding stands for its cache: with
		// another value, go vet checks again and compiles nothing again.
		nonce, err := cacheNonce(o.cache)
		if err != nil {
			return command{}, err
		}
		args = []string{l.bin, "vet", "-json", "-printf.funcs=" + nonce}
	case staticcheckTool:
		checks, err := staticcheckChecks(o.golyze)
		if err != nil {
			return command{}, err
		}
		extra["STATICCHECK_CACHE"] = o.cache
		args = []string{l.bin, "-f", "json", "-checks", strings.Join(checks, ",")}
	default:
		return command{}, fmt.Errorf("no way to time %s", l.name)
	}
	if o.procs > 0 {
		n := strconv.Itoa(o.procs)
		extra["GOMAXPROCS"] = n
		switch l.name {
		case goVetTool:
			args = append(args, "-p", n)
		case "golyze", "golyze-base":
			args = append(args, "-j", n)
		}
	}
	args = append(args, r.patterns(w.repo(r))...)
	return command{dir: w.repo(r), env: c.env(w, r, extra), args: args, timeout: 30 * time.Minute}, nil
}

// cacheNonce returns a name that stays the same until the directory is emptied.
func cacheNonce(dir string) (string, error) {
	name := filepath.Join(dir, "nonce")
	if data, err := os.ReadFile(name); err == nil {
		return string(data), nil
	}
	nonce := fmt.Sprintf("golyzeBench%d", time.Now().UnixNano())
	return nonce, os.WriteFile(name, []byte(nonce), 0o644)
}

// staticcheckChecks returns the checks of staticcheck that a .golyze.yaml turns
// on. Named one by one, they also go before a staticcheck.conf of the repository.
func staticcheckChecks(config string) ([]string, error) {
	rules, err := rulesOf(config)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, id := range rules {
		if id == "unused/unused-object" {
			out = append(out, "U1000")
		} else if check, ok := strings.CutPrefix(id, "staticcheck/"); ok {
			out = append(out, check)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s has no rule of staticcheck", config)
	}
	return out, nil
}

func rulesOf(config string) ([]string, error) {
	data, err := os.ReadFile(config)
	if err != nil {
		return nil, err
	}
	var c struct{ Rules map[string]string }
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", config, err)
	}
	return slices.Sorted(maps.Keys(c.Rules)), nil
}

// Report is the part of golyze's JSON output the harness reads.
type Report struct {
	Issues []struct {
		FromLinter string
		Text       string
		Pos        struct {
			Filename string
			Line     int
			Column   int
		}
	}
}

type runResult struct {
	Usage  Usage
	Found  int     // the number of findings
	Report *Report // golyze's
	Log    string  // what it wrote to stderr
}

// lint runs a linter once.
func lint(c *Corpus, w Workdir, l linter, r Repo, o runOpts) (runResult, error) {
	var stdout, stderr bytes.Buffer
	if err := os.MkdirAll(o.cache, 0o755); err != nil {
		return runResult{}, err
	}
	cmd, err := l.command(c, w, r, o)
	if err != nil {
		return runResult{}, err
	}
	cmd.stdout, cmd.stderr = &stdout, &stderr
	u, err := cmd.run()
	if l.name == "golyze" && headDelay > 0 {
		t := time.Now()
		time.Sleep(time.Duration(float64(u.Wall) * headDelay))
		u.Wall += time.Since(t)
	}
	res := runResult{Usage: u, Log: stderr.String()}
	if err != nil {
		return res, err
	}
	// golyze and staticcheck exit with 1 when they found something, and go vet
	// only without -json.
	if u.Exit != 0 && (l.name == goVetTool || u.Exit != 1) {
		return res, fmt.Errorf("%s exit %d: %s", l.name, u.Exit, errorLines(stderr.String()))
	}
	switch l.name {
	case goVetTool, staticcheckTool:
		read := readVet
		if l.name == staticcheckTool {
			read = readStaticcheck
		}
		found, err := read(stdout.Bytes())
		res.Found = len(found)
		return res, err
	}
	res.Report = &Report{}
	if err := json.Unmarshal(lastJSON(stdout.Bytes()), res.Report); err != nil {
		return res, fmt.Errorf("%s: unreadable JSON report: %v", l.name, err)
	}
	res.Found = len(res.Report.Issues)
	return res, nil
}

// errorLines returns the end of what a tool wrote to stderr.
func errorLines(stderr string) string {
	// A Go crash ends in goroutine stacks; the cause is at its start.
	for _, marker := range []string{"panic: ", "fatal error: "} {
		if i := strings.Index(stderr, marker); i >= 0 {
			return firstLines(stderr[i:], 12)
		}
	}
	return lastLines(stderr, 6)
}

// lastJSON drops anything printed before the report object.
func lastJSON(b []byte) []byte {
	if i := bytes.IndexByte(b, '{'); i >= 0 {
		return b[i:]
	}
	return b
}

// headDelay, from GOLYZE_BENCH_HEAD_DELAY, adds this fraction of each
// golyze run's wall time to it by sleeping after the run: a slowdown of known
// size, which tells how small a change the Bench gate detects. golyze-base
// and the other tools are not delayed.
var headDelay float64

func linters(c *Corpus, w Workdir, names []string) ([]linter, error) {
	if v := os.Getenv("GOLYZE_BENCH_HEAD_DELAY"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || f > 1 {
			return nil, fmt.Errorf("GOLYZE_BENCH_HEAD_DELAY=%q: want a fraction between 0 and 1", v)
		}
		headDelay = f
	}
	var out []linter
	for _, n := range names {
		bin := w.bin(n)
		var err error
		if env := os.Getenv("GOLYZE_BENCH_" + envName(n)); env != "" {
			bin = env
		} else if n == goVetTool {
			out = append(out, linter{name: n, bin: "go"}) // the one of the pinned toolchain
			continue
		} else if n != "golyze-base" {
			err = buildTool(c, w, n)
		}
		if err != nil {
			return nil, err
		}
		if !fileExists(bin) {
			return nil, fmt.Errorf("%s not found at %s (set GOLYZE_BENCH_%s)", n, bin, envName(n))
		}
		abs, err := filepath.Abs(bin)
		if err != nil {
			return nil, err
		}
		out = append(out, linter{name: n, bin: abs})
	}
	return out, nil
}

func envName(tool string) string {
	b := []byte(tool)
	for i, ch := range b {
		switch {
		case ch == '-':
			b[i] = '_'
		case ch >= 'a' && ch <= 'z':
			b[i] = ch - 'a' + 'A'
		}
	}
	return string(b)
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	return strings.Join(lines[:min(n, len(lines))], "\n")
}
