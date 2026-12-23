package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// linter knows how to invoke one compared tool with a given configuration.
type linter struct {
	name string
	bin  string
}

type runOpts struct {
	config  string // path to a golangci-lint v2 configuration
	golyze  string // path to the equivalent golyze.yaml
	report  string // where golangci-lint writes its JSON report
	procs   int    // 0 leaves the tool's default
	cache   string // tool cache directory
	gocache string
	enable  []string // golangci-lint: the linters to run instead of those in config
	verbose bool
}

// golyzeHonoring is golyze built to honor the suppression comments that
// golangci-lint honors, for the commands that compare what the two find. The
// commands that time golyze run the one that is released.
const golyzeHonoring = "golyze-honoring"

// golangciAligned is golangci-lint built with golyze's versions of the
// linters, for the commands that compare what the two find: a difference
// between two versions of a linter would look like a bug in golyze. The
// commands that time golangci-lint, and admit, run the pinned one as it is.
const golangciAligned = "golangci-lint-aligned"

func (l linter) command(c *Corpus, w Workdir, r Repo, o runOpts) command {
	extra := map[string]string{"GOCACHE": o.gocache, "GOPROXY": "off"}
	var args []string
	switch l.name {
	case "golangci-lint", golangciAligned:
		extra["GOLANGCI_LINT_CACHE"] = o.cache
		args = []string{l.bin, "run", "-c", o.config,
			"--issues-exit-code", "0", "--max-issues-per-linter", "0", "--max-same-issues", "0",
			"--show-stats=false", "--allow-parallel-runners", "--output.json.path", o.report}
		if len(o.enable) > 0 {
			args = append(args, "--enable-only", strings.Join(o.enable, ","))
		}
		if o.verbose {
			args = append(args, "-v")
		}
	case "golyze", "golyze-base", golyzeHonoring:
		extra["GOLYZE_CACHE"] = o.cache
		args = []string{l.bin, "run", "--format", "json", "--config", o.golyze}
	case "guff":
		extra["GUFF_CACHE"] = o.cache
		args = []string{l.bin, "run", "-c", o.config,
			"--issues-exit-code", "0", "--timeout", "0", "--show-stats=false", "--out-format", "json"}
	}
	if o.procs > 0 {
		n := strconv.Itoa(o.procs)
		extra["GOMAXPROCS"] = n
		extra["RAYON_NUM_THREADS"] = n
		args = append(args, "-j", n)
	}
	args = append(args, r.patterns(w.repo(r))...)
	return command{dir: w.repo(r), env: c.env(w, r, extra), args: args, timeout: 30 * time.Minute}
}

// Report is the part of golangci-lint's JSON output the harness reads; guff
// writes the same shape.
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

func (r Report) byLinter() map[string]int {
	m := map[string]int{}
	for _, is := range r.Issues {
		m[is.FromLinter]++
	}
	return m
}

type runResult struct {
	Usage  Usage
	Report *Report
	Stderr string
}

// lint runs a linter once, keeping its JSON report and the tail of stderr.
func lint(c *Corpus, w Workdir, l linter, r Repo, o runOpts) (runResult, error) {
	var stdout, stderr bytes.Buffer
	if err := os.MkdirAll(o.cache, 0o755); err != nil {
		return runResult{}, err
	}
	reportFile, err := os.CreateTemp("", "golyze-bench-report-*.json")
	if err != nil {
		return runResult{}, err
	}
	defer func() { _ = os.Remove(reportFile.Name()) }()
	if err := reportFile.Close(); err != nil {
		return runResult{}, err
	}
	o.report = reportFile.Name()
	cmd := l.command(c, w, r, o)
	cmd.stdout, cmd.stderr = &stdout, &stderr
	u, err := cmd.run()
	if l.name == "golyze" && headDelay > 0 {
		t := time.Now()
		time.Sleep(time.Duration(float64(u.Wall) * headDelay))
		u.Wall += time.Since(t)
	}
	res := runResult{Usage: u, Stderr: stderr.String()}
	if err != nil {
		return res, err
	}
	// No flag changes what an exit code of golyze means: 1 means it found issues.
	if u.Exit != 0 && (!strings.HasPrefix(l.name, "golyze") || u.Exit != 1) {
		return res, fmt.Errorf("%s exit %d: %s", l.name, u.Exit, errorLines(res.Stderr))
	}
	raw := stdout.Bytes()
	if l.name == "golangci-lint" || l.name == golangciAligned {
		if raw, err = os.ReadFile(o.report); err != nil {
			return res, err
		}
	}
	var rep Report
	if err := json.Unmarshal(lastJSON(raw), &rep); err != nil {
		return res, fmt.Errorf("%s: unreadable JSON report: %v", l.name, err)
	}
	res.Report = &rep
	return res, nil
}

// errorLines keeps the stderr lines that are not -v progress logging, where
// golangci-lint puts the actual failure.
func errorLines(stderr string) string {
	// A Go crash ends in goroutine stacks; the cause is at its start.
	for _, marker := range []string{"panic: ", "fatal error: "} {
		if i := strings.Index(stderr, marker); i >= 0 {
			return firstLines(stderr[i:], 12)
		}
	}
	var keep []string
	for line := range strings.SplitSeq(stderr, "\n") {
		if line != "" && !strings.HasPrefix(line, "level=info") {
			keep = append(keep, line)
		}
	}
	return lastLines(strings.Join(keep, "\n"), 6)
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
		} else if n == "golyze" || n == golyzeHonoring {
			err = buildGolyze(c, w, n)
		} else if n == golangciAligned {
			err = buildGolangci(c, w, bin, nil)
		}
		if err != nil {
			return nil, err
		}
		if !fileExists(bin) {
			return nil, fmt.Errorf("%s not found at %s (run `go run ./bench tools`, or set GOLYZE_BENCH_%s)", n, bin, envName(n))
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
