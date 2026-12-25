package cli

import (
	"bytes"
	"compress/gzip"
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
		"golyze.yaml":            "rules:\n  local/r: error\n",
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
	if out, err := exec.Command(bin, "baseline", "record").CombinedOutput(); err != nil || !strings.HasPrefix(string(out), "recorded 1 finding in ") {
		t.Errorf("baseline record: %v:\n%s", err, out)
	}
	if out, err := exec.Command(bin, "run", "--format", "text").CombinedOutput(); err != nil || string(out) != "golyze: pass: 0 findings in 1 package; 1 in the baseline not shown\n" {
		t.Errorf("run with a baseline: %v:\n%s", err, out)
	}
}

// A Go rule is built to be explained, also when it is off.
func TestExplainGoRule(t *testing.T) {
	bin := goRuleModule(t, `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{r}

var r = &analysis.Analyzer{Name: "r", Doc: "Report the thing.\n\nThe whole story.", URL: "https://example.com/r", Run: func(*analysis.Pass) (any, error) { return nil, nil }}

func init() { r.Flags.Int("limit", 3, "") }
`)
	if err := os.WriteFile("golyze.yaml", []byte("rules:\n  local/r: off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := `local/r: Report the thing.

  The whole story.

URL: https://example.com/r

Options:
  limit (int, default 3)

Level here: off (golyze.yaml:2)
Defined in: .golyze/rules
`
	if out, err := exec.Command(bin, "explain", "local/r").CombinedOutput(); err != nil || string(out) != want {
		t.Errorf("%v:\n%s", err, out)
	}
	// Only golyze.yaml gives a Go rule a premise.
	if err := os.WriteFile("golyze.yaml", []byte("rules:\n  local/r: {level: error, premise: {go: \"<1.22\"}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	premise := "Level here: error (golyze.yaml:2)\nPremise: go <1.22  (does not hold: go.mod has 1.27)\n"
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
	if err := os.WriteFile("golyze.yaml", []byte("rules:\n  local/r: warning\n"), 0o644); err != nil {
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
	put(t, map[string]string{"golyze.yaml": "rules:\n  local/r: error\n", "main.go": "package main\n\nfunc main() {}\n"})
	cmd := exec.Command(bin, "run")
	out, _ := cmd.CombinedOutput()
	got := string(out)
	if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(got, filepath.Join(".golyze", "rules")+": nil *Analyzer\n") || strings.Contains(got, "panic") {
		t.Errorf("exit %d:\n%s", code, got)
	}
}
