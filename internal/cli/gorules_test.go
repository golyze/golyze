package cli

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

// goRuleModule makes a module with the Go rule local/r the working directory
// and returns a golyze to run there. Delegation replaces the process, so it
// cannot be tested through Main.
func goRuleModule(t *testing.T, rules string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds golyze")
	}
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	files := goRuleFiles(t, rules)
	builtGolyze.Do(func() { builtGolyze.bin, builtGolyze.err = buildGolyze(src) })
	if builtGolyze.err != nil {
		t.Fatal(builtGolyze.err)
	}
	module(t, files)
	return builtGolyze.bin
}

// builtGolyze is the golyze that the tests of this process share. TestMain
// removes it.
var builtGolyze struct {
	sync.Once
	bin string
	err error
}

func buildGolyze(src string) (string, error) {
	dir, err := os.MkdirTemp("", "golyze-test-")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "golyze")
	// `just test-cli` has built one for all of its processes. TestMain removes the
	// directory that it is in, so each has a link of its own.
	if built := os.Getenv("GOLYZE_TEST_GOLYZE"); built != "" {
		return bin, os.Link(built, bin)
	}
	build := exec.Command("go", "build", "-o", bin, "./cmd/golyze")
	build.Dir = src
	if out, err := build.CombinedOutput(); err != nil {
		return bin, fmt.Errorf("%w:\n%s", err, out)
	}
	return bin, nil
}

// goRuleFiles is a module with the Go rule local/r.
func goRuleFiles(t *testing.T, rules string) map[string]string {
	t.Helper()
	sum, err := os.ReadFile(filepath.Join("..", "..", "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"go.mod":                 "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":           "rules:\n  local/r: error\n",
		"main.go":                "package main\n\nfunc main() {}\n",
		".golyze/rules/go.mod":   "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
		".golyze/rules/go.sum":   string(sum),
		".golyze/rules/rules.go": rules,
	}
}

// No process may stay behind when golyze is killed while a Go rule runs.
func TestKilledWithGoRules(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"os"
	"strconv"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) {
	if err := os.WriteFile("pid.tmp", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename("pid.tmp", "pid"); err != nil {
		return nil, err
	}
	for {
	}
}}}
`)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		_ = os.Remove("pid")
		var stderr bytes.Buffer
		cmd := exec.Command(bin, "run", "--no-cache")
		cmd.Stderr = &stderr
		// Without it, Wait waits for a process left behind to close stderr.
		cmd.WaitDelay = time.Second
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := waitForPID(t, cmd, &stderr)
		if err := cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
		p, err := os.FindProcess(pid)
		if err != nil {
			t.Fatal(err)
		}
		if p.Signal(syscall.Signal(0)) == nil {
			_ = p.Kill()
			t.Errorf("%v: the process running the rule outlived golyze", sig)
		}
	}
}

// What a Go rule prints is not part of what golyze prints, whenever and however it does.
func TestGoRulesPrintToStderr(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/tools/go/analysis"
)

var logger = log.New(os.Stdout, "printed by a logger ", 0)

func say(in string) {
	fmt.Println("printed in", in)
	logger.Println("in", in)
	_, _ = syscall.Write(1, []byte("printed to file 1 in "+in+"\n"))
	cmd := exec.Command("echo", "printed by a process in", in)
	cmd.Stdout = os.Stdout
	_ = cmd.Run()
}

func init() {
	say("init")
	if os.Args[1] == "explain" {
		left := exec.Command("sleep", "30")
		_ = left.Start()
		_ = os.WriteFile("left", []byte(strconv.Itoa(left.Process.Pid)), 0o644)
	}
}

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	say("Run")
	done := make(chan bool)
	go func() {
		say("a goroutine")
		close(done)
	}()
	<-done
	pass.Reportf(pass.Files[0].Package, "found")
	return nil, nil
}}}
`)
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/r: error\n  modernize/any: error\n"})
	const code = "package main\n\nvar x interface{}\n\nfunc main() {}\n"
	for _, tc := range []struct{ name, args string }{
		{"run", "run --no-cache --format json"},
		{"a run that starts golyze again", "run --no-cache --fix --format json"},
		{"another command", "rule stats --format json"},
	} {
		put(t, map[string]string{"main.go": code})
		cmd := exec.Command(bin, strings.Fields(tc.args)...)
		var stdout, stderr strings.Builder
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if !json.Valid([]byte(stdout.String())) {
			t.Errorf("%s: standard output is no JSON:\n%s", tc.name, &stdout)
		}
		for _, in := range []string{"init", "Run", "a goroutine"} {
			for _, want := range []string{"printed in ", "printed by a logger in ", "printed to file 1 in ", "printed by a process in "} {
				if !strings.Contains(stderr.String(), want+in+"\n") {
					t.Errorf("%s: standard error lacks %q:\n%s", tc.name, want+in, &stderr)
				}
			}
		}
	}

	// The process that init leaves behind does not hold the output open.
	cmd := exec.Command(bin, "explain", "local/r")
	cmd.WaitDelay = 5 * time.Second
	if out, err := cmd.Output(); err != nil || bytes.Contains(out, []byte("printed")) {
		t.Errorf("explain: %v\n%s", err, out)
	}
	left, err := strconv.Atoi(read(t, "left"))
	if err != nil {
		t.Fatal(err)
	}
	_ = syscall.Kill(left, syscall.SIGKILL)
	for range 500 {
		if syscall.Kill(left, 0) != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// As with golyze run | head -1.
	for _, args := range []string{"run", "run --fix"} {
		put(t, map[string]string{"main.go": code})
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		cmd := exec.Command(bin, strings.Fields(args)...)
		cmd.Stdout = w
		_ = cmd.Run()
		_ = w.Close()
		// The golyze that reports the fixes dies of the signal, and this one says so.
		status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
		died := status.Signaled() && status.Signal() == syscall.SIGPIPE
		if !died && status.ExitStatus() != 128+int(syscall.SIGPIPE) {
			t.Errorf("%s without a reader: %v", args, cmd.ProcessState)
		}
	}
}

// waitForPID returns the process that runs the rule, once it does.
func waitForPID(t *testing.T, cmd *exec.Cmd, stderr *bytes.Buffer) int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		b, err := os.ReadFile("pid")
		if err != nil {
			continue
		}
		pid, err := strconv.Atoi(string(b))
		if err != nil {
			t.Fatal(err)
		}
		return pid
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	t.Fatalf("the rule did not run:\n%s", stderr)
	return 0
}

// The profile flags describe the golyze that runs the rules, whose output and
// exit code are golyze's. A baseline holds what they report too.
func TestProfilesWithGoRules(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var sink []byte

func Allocate() { sink = make([]byte, 64<<20) }

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	Allocate()
	pass.Reportf(pass.Files[0].Name.Pos(), "found")
	return nil, nil
}}}
`)
	cmd := exec.Command(bin, "run", "--no-cache", "--format", "text", "-cpuprofile", "cpu", "-memprofile", "mem", "-trace", "trace")
	out, err := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "found (local/r)") {
		t.Fatalf("%v:\n%s", err, out)
	}
	unzip := func(name string) string {
		t.Helper()
		f, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		z, err := gzip.NewReader(f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := io.ReadAll(z)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return string(b)
	}
	unzip("cpu")
	if !strings.Contains(unzip("mem"), "example.com/m/rules.Allocate") {
		t.Error("the allocation profile does not cover the rule")
	}
	if b, err := os.ReadFile("trace"); err != nil || !bytes.HasPrefix(b, []byte("go 1.")) {
		t.Errorf("trace: %d bytes, %v", len(b), err)
	}
	updateWith(t, bin, "local/r: 1 more\n"+matches)
	if out, err := exec.Command(bin, "run", "--format", "text").CombinedOutput(); err != nil || cachetest.Untimed(string(out)) != "golyze: pass: 0 findings in 1 package; 1 in the baseline not shown\n" {
		t.Errorf("run with a baseline: %v:\n%s", err, out)
	}
}

// A CI cache can be inside the repository, and git refuses a checkout that
// another user owns. golyze is built there with the rules, and the revision of
// that repository says nothing about it.
func TestGoRulesInCheckoutThatGitRefuses(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "found")
	return nil, nil
}}}
`)
	if err := os.Mkdir(".git", 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	git := "#!/bin/sh\necho 'fatal: detected dubious ownership in repository' >&2\nexit 128\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOLYZE_CACHE", filepath.Join(".cache", "golyze"))
	out, err := exec.Command(bin, "run", "--format", "text").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "found (local/r)") {
		t.Fatalf("%v:\n%s", err, out)
	}
	built, err := filepath.Glob(filepath.Join(".cache", "golyze", "*", "*", "golyze"))
	if err != nil || len(built) != 1 {
		t.Fatalf("golyze with the Go rules: %q, %v", built, err)
	}
	// Neither the version of the user's repository nor that of the generated module.
	want, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(built[0], "version").CombinedOutput(); err != nil || string(out) != string(want) {
		t.Errorf("version: %v:\n%swant %s", err, out, want)
	}
}

// A Go rule is built to be explained, also when it is off.
func TestExplainGoRule(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"os"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{r, reads}

var reads = &analysis.Analyzer{Name: "reads", Doc: "Reads a file.", Run: func(*analysis.Pass) (any, error) { return os.ReadFile("x") }}

var r = &analysis.Analyzer{Name: "r", Doc: "Report the thing.\n\nThe whole story.", URL: "https://example.com/r", Run: func(*analysis.Pass) (any, error) { return nil, nil }}

func init() { r.Flags.Int("limit", 3, "") }
`)
	if err := os.WriteFile(".golyze.yaml", []byte("rules:\n  local/r: off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := `local/r: Report the thing.

  The whole story.

URL: https://example.com/r

Options:
  limit (int, default 3)

Level here: off (.golyze.yaml:2)
Defined in: .golyze/rules
`
	if out, err := exec.Command(bin, "explain", "local/r").CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("%v:\n%s", err, out)
	}
	reads := "\nIn a go.vet file: go test fails a package when the rule opens a file or reads the environment by itself, as it can here: .golyze/rules/rules.go:11: uses os.ReadFile\n"
	if out, err := exec.Command(bin, "explain", "local/reads").CombinedOutput(); err != nil || !strings.HasSuffix(string(out), reads) {
		t.Errorf("%v:\n%s", err, out)
	}
	// Only .golyze.yaml gives a Go rule a premise.
	if err := os.WriteFile(".golyze.yaml", []byte("rules:\n  local/r: {level: error, premise: {go: \"<1.22\"}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	premise := "Level here: error (.golyze.yaml:2)\nPremise: go <1.22  (does not hold: go.mod has 1.27)\n"
	if out, err := exec.Command(bin, "explain", "local/r").CombinedOutput(); err != nil || !strings.Contains(string(out), premise) {
		t.Errorf("%v:\n%s", err, out)
	}
	out, err := exec.Command(bin, "explain", "local/q").CombinedOutput()
	if err == nil || !strings.Contains(string(out), `unknown rule "local/q" (did you mean local/r?)`) {
		t.Errorf("%v:\n%s", err, out)
	}
}

// Nor may the golyze that lints the state before the change.
func TestKilledDuringAComparison(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"os"
	"strconv"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "found")
	if _, err := os.Stat("before"); err != nil {
		return nil, nil
	}
	pid := os.Getenv("TEST_PID")
	if err := os.WriteFile(pid+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(pid+".tmp", pid); err != nil {
		return nil, err
	}
	for {
	}
}}}
`)
	t.Setenv("GOLYZE_CACHE", t.TempDir())
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_PID", filepath.Join(dir, "pid"))
	put(t, map[string]string{"before": "", ".gitignore": "pid*\n"})
	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	if err := os.Remove("before"); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(bin, "run", "--new=HEAD")
	cmd.Stderr = &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := waitForPID(t, cmd, &stderr)
	if pid == cmd.Process.Pid {
		t.Error("the rule ran on the state before the change in golyze itself")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	p, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); p.Signal(syscall.Signal(0)) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = p.Kill()
			t.Fatal("the process running the rule outlived golyze")
		}
	}
}

// A finding of a Go rule at warning fails the run that denies warnings.
func TestDenyWarningsWithGoRules(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "found")
	return nil, nil
}}}
`)
	if err := os.WriteFile(".golyze.yaml", []byte("rules:\n  local/r: warning\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for code, args := range [][]string{{"run"}, {"run", "--deny-warnings"}} {
		cmd := exec.Command(bin, append(args, "--format", "text")...)
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState.ExitCode() != code || !strings.Contains(string(out), "found (local/r)") {
			t.Errorf("%v: %v, exit %d, want %d:\n%s", args, err, cmd.ProcessState.ExitCode(), code, out)
		}
	}
}

// A golyze with Go rules refuses a module that go vet would refuse, which it
// otherwise crashes on.
func TestRunWithAnInvalidGoRule(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{nil}
`)
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/r: error\n", "main.go": "package main\n\nfunc main() {}\n"})
	cmd := exec.Command(bin, "run")
	out, _ := cmd.CombinedOutput()
	got := string(out)
	if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(got, filepath.Join(".golyze", "rules")+": nil *Analyzer\n") || strings.Contains(got, "panic") {
		t.Errorf("exit %d:\n%s", code, got)
	}
}

// A finding that golyze cannot show fails the run, unless the configuration
// drops the rule's findings there anyway.
func TestGoRuleFindingThatCannotBeShown(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{
	{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		pass.Report(analysis.Diagnostic{Message: "about the package"})
		return nil, nil
	}},
	{Name: "txt", Doc: "txt", Run: func(pass *analysis.Pass) (any, error) {
		f := pass.Fset.AddFile("notes.txt", -1, 1)
		pass.Reportf(f.Pos(0), "in a text file")
		pass.Reportf(pass.Files[0].Name.Pos(), "in a Go file")
		return nil, nil
	}},
}
`)
	const rules = "rules:\n  local/r: error\n  local/txt: error\n"
	lint := func(config string, code int, wants ...string) {
		t.Helper()
		put(t, map[string]string{".golyze.yaml": config})
		cmd := exec.Command(bin, "run", "--format", "text")
		out, _ := cmd.CombinedOutput()
		if code == 0 && strings.Contains(string(out), "cannot show") {
			t.Errorf("%q: passes and says:\n%s", config, out)
		}
		if got := cmd.ProcessState.ExitCode(); got != code {
			t.Errorf("%q: exit %d, want %d:\n%s", config, got, code, out)
		}
		for _, want := range wants {
			if !strings.Contains(string(out), want) {
				t.Errorf("%q: no %q in:\n%s", config, want, out)
			}
		}
	}
	// At shadow the run passes, also from the cache, and says nothing of it. A
	// raise then fails, so the result of that run is not taken over.
	const shadow = "rules:\n  local/r: shadow\n  local/txt: shadow\n"
	for range 2 {
		lint(shadow, 0, "golyze: pass: 0 findings in 1 package\n")
	}
	// Twice, since the first run must leave no result that passes.
	for range 2 {
		lint(rules, 2,
			`example.com/m: local/r: cannot show a finding without a position (the rule has to report it in a Go file): "about the package"`,
			`example.com/m: local/txt: cannot show a finding at notes.txt:1:1, which is not in a Go file (the rule has to report it in a Go file): "in a text file"`,
			"in a Go file (local/txt)")
	}
	put(t, map[string]string{"other.go": "package main\n"})
	lint(shadow+"overrides:\n  - files: [other.go]\n    rules:\n      local/r: error\n", 2, "local/r: cannot show a finding without a position")
	lint(rules+"overrides:\n  - files: [other.go]\n    rules:\n      local/r: shadow\n      local/txt: shadow\n", 2, "local/r: cannot show a finding without a position")
	if err := os.Remove("other.go"); err != nil {
		t.Fatal(err)
	}
	lint(rules+"ignores: [\"**/*.txt\", main.go]\n", 0)
	lint(rules+"overrides:\n  - files: [main.go, \"*.txt\"]\n    rules:\n      local/r: off\n      local/txt: off\n", 0)
}

// golyze run says nothing of such a finding at shadow, so the commands that
// judge a rule do, and go on with the others.
func TestJudgingAGoRuleWithFindingsThatCannotBeShown(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{
	{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		pass.Report(analysis.Diagnostic{Message: "about the package"})
		if pass.Pkg.Name() == "main" {
			pass.Reportf(pass.Files[0].Name.Pos(), "in a Go file")
		}
		return nil, nil
	}},
	{Name: "ok", Doc: "ok", Run: func(pass *analysis.Pass) (any, error) {
		pass.Reportf(pass.Files[0].Name.Pos(), "fine")
		return nil, nil
	}},
}
`)
	put(t, map[string]string{".golyze.yaml": "rules:\n  local/r: shadow\n  local/ok: shadow\n", "a/a.go": "package a\n"})
	t.Setenv("GOLYZE_STATE", t.TempDir())
	run := func(args ...string) (stdout, stderr string) {
		t.Helper()
		var out, errs bytes.Buffer
		cmd := exec.Command(bin, args...)
		cmd.Stdout, cmd.Stderr = &out, &errs
		if err := cmd.Run(); err != nil {
			t.Fatalf("golyze %s: %v\n%s%s", strings.Join(args, " "), err, &out, &errs)
		}
		return out.String(), cachetest.Untimed(errs.String())
	}
	const says = `golyze: example.com/m: local/r: cannot show a finding without a position (the rule has to report it in a Go file): "about the package", and the same in 1 other package; golyze run leaves it out at shadow, and fails at warning and error` + "\n"
	if _, errs := run("run"); errs != "" {
		t.Errorf("golyze run says:\n%s", errs)
	}
	run("feedback", "local/r", "main.go:1", "--useful")
	// Packages come from the cache, then the whole result, then all but one
	// package from the cache.
	for i, change := range []map[string]string{nil, nil, {"a/a.go": "package a\n\nvar A int\n"}} {
		put(t, change)
		if out, errs := run("rule", "sample", "local/r"); errs != says || !strings.Contains(out, "in a Go file") || !strings.Contains(out, "1 of 1 finding, 1 judged\n") {
			t.Errorf("golyze rule sample, run %d:\n%s\n%s", i, out, errs)
		}
	}
	if out, errs := run("rule", "sample", "local/ok"); errs != "" || !strings.Contains(out, "2 of 2 findings") {
		t.Errorf("the sample of another rule:\n%s\n%s", out, errs)
	}
	// All that can be shown is judged useful, which says nothing of the rest.
	if out, errs := run("rule", "stats"); errs != says || !strings.Contains(out, "local/r   shadow         1       1     too few") || strings.Contains(out, "meets the 10% bar") {
		t.Errorf("golyze rule stats:\n%s\n%s", out, errs)
	}
}

// cgo's copies in the build cache have no .go suffix. A finding there is in
// generated code, and does not fail the run.
func TestGoRuleFindingInCgoOutput(t *testing.T) {
	if out, err := exec.Command("go", "env", "CGO_ENABLED").Output(); err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Skip("needs cgo")
	}
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		for _, d := range f.Decls {
			pass.Reportf(d.Pos(), "a declaration")
		}
	}
	return nil, nil
}}}
`)
	// A flag that golyze does not pass to cgo itself, so that the go command
	// does.
	put(t, map[string]string{"main.go": "package main\n\n// #cgo CFLAGS: -ftrapping-math\nimport \"C\"\n\nfunc main() {}\n"})
	t.Setenv("CGO_CFLAGS_ALLOW", "-ftrapping-math")
	cmd := exec.Command(bin, "run", "--format", "text")
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "main.go:6:1: error: a declaration (local/r)") {
		t.Fatalf("exit %d:\n%s", cmd.ProcessState.ExitCode(), out)
	}
}

// go.mod has the configuration of its own directory, and is reported once,
// whatever packages the run and the one before it name.
func TestGoRuleFindingInGoMod(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"os"
	"path/filepath"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	dir := filepath.Dir(pass.Fset.Position(pass.Files[0].Pos()).Filename)
	for {
		name := filepath.Join(dir, "go.mod")
		if data, err := os.ReadFile(name); err == nil {
			f := pass.Fset.AddFile(name, -1, len(data))
			f.SetLinesForContent(data)
			pass.Reportf(f.LineStart(3), "in go.mod")
			return nil, nil
		}
		dir = filepath.Dir(dir)
	}
}}}
`)
	const on = "rules:\n  local/r: error\n"
	put(t, map[string]string{"a/a.go": "package a\n", "z/z.go": "package z\n"})
	for _, tc := range []struct {
		root, nested string
		found        bool
	}{{on, "{}\n", true}, {on, "extends: [../.golyze.yaml]\n", true}, {"{}\n", "{}\n", false}} {
		put(t, map[string]string{".golyze.yaml": tc.root, "a/.golyze.yaml": tc.nested})
		for _, target := range []string{"./...", "./z", "./..."} {
			out, err := exec.Command(bin, "run", "--format", "text", target).CombinedOutput()
			if n := strings.Count(string(out), "go.mod:3:1: error: in go.mod (local/r)"); tc.found != (n == 1) {
				t.Errorf("root %q, nested %q, %s: %v\n%s", tc.root, tc.nested, target, err, out)
			}
		}
	}
}

// A Go rule gets the path of go.mod and the go version in the form that go test
// gives it, and a cached run sees an edit of either.
func TestGoRuleModule(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"go/version"
	"os"
	"strings"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	data, err := os.ReadFile(pass.Module.GoMod)
	if err != nil {
		return nil, err
	}
	if version.Compare(pass.Module.GoVersion, "go1.22") >= 0 && strings.Contains(string(data), "// banned") {
		pass.Reportf(pass.Files[0].Name.Pos(), "banned at %s", pass.Module.GoVersion)
	}
	return nil, nil
}}}
`)
	for _, tc := range []struct{ goMod, want string }{
		{"go 1.25\n", ""},
		{"go 1.25\n\n// banned\n", "banned at go1.25"},
		{"go 1.26\n\n// banned\n", "banned at go1.26"},
		{"go 1.26\n", ""},
	} {
		put(t, map[string]string{"go.mod": "module example.com/m\n\n" + tc.goMod})
		out, err := exec.Command(bin, "run", "--format", "text").CombinedOutput()
		if found := strings.Contains(string(out), "banned"); found != (tc.want != "") || !strings.Contains(string(out), tc.want) {
			t.Errorf("go.mod %q: %v\n%s", tc.goMod, err, out)
		}
	}
}
