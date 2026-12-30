package cli

import (
	"bytes"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The signals that the test binary ignored when it started. signal.Notify, which
// a command that a test runs in this process calls, has signal.Ignored report
// false from then on, while the processes it starts still ignore the signal.
var ignoredAtStart = map[os.Signal]bool{
	os.Interrupt:    signal.Ignored(os.Interrupt),
	syscall.SIGTERM: signal.Ignored(syscall.SIGTERM),
	syscall.SIGHUP:  signal.Ignored(syscall.SIGHUP),
	syscall.SIGQUIT: signal.Ignored(syscall.SIGQUIT),
	os.Kill:         signal.Ignored(os.Kill),
}

// A golyze that is stopped while it applies fixes leaves the files as they
// were, no process, and nothing in the directory for temporary files.
func TestStoppedDuringFixes(t *testing.T) {
	bin := goRuleModule(t, `package rules

import (
	"bytes"
	"go/ast"
	"os"
	"strconv"

	"golang.org/x/tools/go/analysis"
)

// It reads the file itself, and must see the text with the fix.
var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	text, err := os.ReadFile(pass.Fset.Position(pass.Files[0].Pos()).Filename)
	if err != nil {
		return nil, err
	}
	if bytes.Contains(text, []byte("print(")) {
		pid := os.Getenv("TEST_PID")
		if err := os.WriteFile(pid+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
			return nil, err
		}
		if err := os.Rename(pid+".tmp", pid); err != nil {
			return nil, err
		}
		for {
		}
	}
	ast.Inspect(pass.Files[0], func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "println" {
			pass.Report(analysis.Diagnostic{Pos: id.Pos(), Message: "m", SuggestedFixes: []analysis.SuggestedFix{{
				TextEdits: []analysis.TextEdit{{Pos: id.Pos(), End: id.End(), NewText: []byte("print")}},
			}}})
		}
		return true
	})
	return nil, nil
}}}
`)
	const src = "package main\n\nfunc main() { println(1) }\n"
	put(t, map[string]string{"main.go": src})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_PID", filepath.Join(dir, "pid"))
	for _, tc := range []struct {
		signal os.Signal
		code   int
	}{{os.Interrupt, 130}, {syscall.SIGTERM, 143}, {syscall.SIGHUP, 129}, {syscall.SIGQUIT, 2}, {os.Kill, -1}} {
		// golyze leaves it ignored as well, as SIGHUP below nohup, and would
		// not stop.
		if ignoredAtStart[tc.signal] {
			t.Logf("%v: ignored, not sent", tc.signal)
			continue
		}
		temp := t.TempDir()
		t.Setenv("TMPDIR", temp)
		_ = os.Remove("pid")
		var stderr bytes.Buffer
		cmd := exec.Command(bin, "run", "--fix-suggestions")
		cmd.Stderr = &stderr
		cmd.WaitDelay = time.Second
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := waitForPID(t, cmd, &stderr)
		if err := cmd.Process.Signal(tc.signal); err != nil {
			t.Fatal(err)
		}
		_ = cmd.Wait()
		if got := cmd.ProcessState.ExitCode(); got != tc.code {
			t.Errorf("%v: exit %d, want %d: %s", tc.signal, got, tc.code, stderr.String())
		}
		p, err := os.FindProcess(pid)
		if err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); p.Signal(syscall.Signal(0)) == nil; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				_ = p.Kill()
				t.Fatalf("%v: the process running the rule outlived golyze", tc.signal)
			}
		}
		if left, _ := filepath.Glob(filepath.Join(temp, "*golyze-*")); left != nil {
			t.Errorf("%v: left %q", tc.signal, left)
		}
		wantFiles(t, map[string]string{"main.go": src})
	}
}

// A reader of stderr that is gone, as with 2>&1 | head -1, does not stop the
// fixes halfway.
func TestRunFixWithoutAReader(t *testing.T) {
	bin := goRuleModule(t, fixRules)
	put(t, map[string]string{
		".golyze.yaml": "rules:\n  local/r: { level: error, fix: safe }\n  local/broken: { level: error, fix: safe }\n",
		"main.go":      "package main\n\nimport \"log\"\n\nfunc main() {\n\tlog.Println(1)\n\tlog.Fatal(2)\n}\n",
	})
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	cmd := exec.Command(bin, "run", "--fix")
	cmd.Stderr = out
	_ = cmd.Run()
	_ = out.Close()
	wantFiles(t, map[string]string{"main.go": "package main\n\nimport \"log\"\n\nfunc main() {\n\tlog.Print(1)\n\tlog.Fatal(2)\n}\n"})
	if left, _ := filepath.Glob(filepath.Join(temp, "*golyze-*")); left != nil {
		t.Errorf("left %q", left)
	}
}

// nohup has a process ignore SIGHUP.
func TestInterruptibleIgnoresWhatWasIgnored(t *testing.T) {
	// In a process of its own: signal.Reset does not undo signal.Ignore, and a
	// golyze that a later test starts would ignore SIGHUP too.
	const own = "TEST_IGNORE_SIGHUP"
	if os.Getenv(own) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), own+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, out)
		}
		return
	}
	signal.Ignore(syscall.SIGHUP)
	stop, err := newInterruptible()
	if err != nil {
		t.Fatal(err)
	}
	defer stop.end()
	if err := syscall.Kill(os.Getpid(), syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(stop.temp); err != nil {
		t.Error(err)
	}
}
