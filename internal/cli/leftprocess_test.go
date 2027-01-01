package cli

import (
	"context"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/changed"
)

// A process that a rule starts and leaves inherits what golyze reads from the
// golyze with the rule. No run may wait for its end.
func TestRuleLeavesAProcess(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	const on = "rules:\n  local/call: error\n"
	files := map[string]string{".golyze.yaml": "rules: {}\n", "a/.golyze.yaml": on, "a/a.go": "package a\n\nfunc F() { print(1) }\n\nfunc G() {}\n"}
	rule := strings.Replace(callRule("print", "in a"), "import (\n", "import (\n\t\"fmt\"\n\t\"os\"\n\t\"os/exec\"\n", 1)
	rule = strings.Replace(rule, "\tfor _, f", "\tif os.Getenv(\"LEAVE\") == \"run\" {\n\t\tleave(os.Stderr)\n\t}\n\tfor _, f", 1)
	maps.Copy(files, rulesIn(t, "a", rule+`
func init() {
	switch os.Getenv("LEAVE") {
	case "init":
		leave(nil)
	case "init and exit":
		leave(nil)
		os.Exit(7)
	case "init and exit well":
		leave(nil)
		os.Exit(0)
	}
}

func leave(stderr *os.File) {
	cmd := exec.Command("sleep", "600")
	if stderr != nil {
		cmd.Stderr = stderr
	}
	if err := cmd.Start(); err != nil {
		panic(err)
	}
	f, err := os.OpenFile(os.Getenv("PIDS"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	fmt.Fprintln(f, cmd.Process.Pid)
	_ = f.Close()
}
`))
	put(t, files)
	git(t, "init", "-q")
	for _, commit := range []string{"base", "next"} {
		git(t, "add", "-A")
		git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", commit)
		put(t, map[string]string{"a/a.go": "package a\n\nfunc F() { print(1) }\n"})
	}
	const found, none = "a/a.go:3:12: in a (local/call)\n", "0 new since HEAD (1 existing not shown)\n"
	left := t.TempDir()
	t.Cleanup(func() {
		files, _ := filepath.Glob(filepath.Join(left, "*"))
		for _, name := range files {
			b, _ := os.ReadFile(name)
			for line := range strings.FieldsSeq(string(b)) {
				if pid, err := strconv.Atoi(line); err == nil {
					if p, err := os.FindProcess(pid); err == nil {
						_ = p.Kill()
					}
				}
			}
		}
	})
	// The first builds golyze.
	for i, tc := range []struct {
		leave, args, stdout string
		code                int
		stderr              string
	}{
		{"", "--no-cache", found, 1, ""},
		{"init", "--no-cache", found, 1, ""},
		{"init and exit", "--no-cache", "", 2, "exit status 7"},
		{"init and exit well", "--no-cache", "", 2, "ended without a result"},
		{"run", "--no-cache", found, 1, ""},
		{"run", "--no-cache --new=HEAD", nothingSinceHead + none, 0, ""},
		{"init", "--new=HEAD", nothingSinceHead + none, 0, ""},
		// It needs the copy of the repository that the last one had. The
		// process that one left still runs.
		{"init", "--new=HEAD~", strings.Replace(none, "HEAD", "HEAD~", 1), 0, ""},
	} {
		name := "leaves none"
		if tc.leave != "" {
			name = tc.leave + " " + tc.args
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			pids := filepath.Join(left, strconv.Itoa(i))
			// Files, since the process left would hold a pipe open here too.
			output := func(name string) *os.File {
				f, err := os.Create(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = f.Close() })
				return f
			}
			read := func(f *os.File) string {
				if _, err := f.Seek(0, io.SeekStart); err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(f)
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			limit := 90 * time.Second
			if tc.leave == "" {
				limit = 5 * time.Minute
			}
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, append([]string{"run", "--format", "text"}, strings.Fields(tc.args)...)...)
			cmd.Env = append(cmd.Environ(), "LEAVE="+tc.leave, "PIDS="+pids)
			stdout, stderr := output("stdout"), output("stderr")
			cmd.Stdout, cmd.Stderr = stdout, stderr
			_ = cmd.Run()
			if ctx.Err() != nil {
				t.Error("golyze waited for the process")
			}
			out, log := summarized(read(stdout)), read(stderr)
			if code := cmd.ProcessState.ExitCode(); code != tc.code || out != tc.stdout || !strings.Contains(log, tc.stderr) {
				t.Errorf("exit %d, want %d\n%swant\n%sstderr, want %q in it:\n%s", code, tc.code, out, tc.stdout, tc.stderr, log)
			}
			if _, err := os.Stat(pids); tc.leave != "" && err != nil {
				t.Error("the rule left no process")
			}
		})
	}
}

// Whoever reads the warnings can take longer than the other golyze runs. The
// pause keeps one read from taking both lines.
func TestReadFindingsAfterASlowWarning(t *testing.T) {
	script := filepath.Join(t.TempDir(), "findings.sh")
	if err := os.WriteFile(script, []byte("printf '{\"Warning\":\"slow\"}\\n' >&4\nsleep 1\nprintf '{\"Unmatched\":[\"x\"]}\\n' >&4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := readFindings(exec.Command("sh", script), nil, nil, func(string) { time.Sleep(4 * time.Second) })
	if err != nil || len(res.Unmatched) != 1 {
		t.Errorf("got %v, %v", res, err)
	}
}

// More than a pipe holds waits to be read by a process that is gone.
func TestReadFindingsOfAProcessThatReadsNothing(t *testing.T) {
	places := &changed.Places{Modules: map[string]string{}}
	for i := range 10_000 {
		places.Modules[strconv.Itoa(i)] = "directory"
	}
	script := filepath.Join(t.TempDir(), "findings.sh")
	if err := os.WriteFile(script, []byte("sleep 20 &\nexit 7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := readFindings(exec.Command("sh", script), places, nil, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "exit status 7") {
		t.Errorf("got %v", err)
	}
	if time.Since(start) > 15*time.Second {
		t.Error("golyze waited for the process that is left")
	}
}

// The other golyze must be able to finish writing after the closing brace.
func TestReadFindingsToTheLineEnd(t *testing.T) {
	script := filepath.Join(t.TempDir(), "findings.sh")
	if err := os.WriteFile(script, []byte("[ \"$1$3\" = -in-out ] || exit 9\nprintf '{\"Unmatched\":[\"x\"]}' >&4\nsleep 1\nprintf '\\n' >&4 || exit 8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := readFindings(exec.Command("sh", script), nil, nil, func(string) {})
	if err != nil || len(res.Unmatched) != 1 {
		t.Errorf("got %v, %v", res, err)
	}
}
