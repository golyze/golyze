//go:build unix

package load

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A command that is ended, by its context or with golyze by a signal, leaves
// nothing of what it kept in its temporary directory.
func TestEndedCommandLeavesNoTemporaryFiles(t *testing.T) {
	const asGolyze = "GOLYZE_TEST_RUNS_COMMAND"
	script := `: > "$TMPDIR/cc"; : > "$GOTMPDIR/go"; echo started >&2; sleep 30`
	if os.Getenv(asGolyze) != "" {
		cmd := exec.CommandContext(context.Background(), "sh", "-c", script)
		cmd.Stderr = &commandLog{onCommand: func() { _, _ = io.WriteString(os.Stdout, "started\n") }}
		_ = runGroup(cmd)
		return
	}
	left := func(t *testing.T, dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) > 0 {
			t.Errorf("left in the temporary directory: %v %v", entries, err)
		}
	}
	t.Run("cancelled", func(t *testing.T) {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", script)
		cmd.Env = append(os.Environ(), "TMPDIR="+dir, "GOTMPDIR=")
		cmd.Stderr = &commandLog{onCommand: cancel}
		if err := runGroup(cmd); err == nil {
			t.Fatal("the command was not cancelled")
		}
		left(t, dir)
	})
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			if signal.Ignored(sig) {
				t.Skip("the signal is ignored")
			}
			dir := t.TempDir()
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			golyze := exec.Command(self, "-test.run=^TestEndedCommandLeavesNoTemporaryFiles$")
			golyze.Env = append(os.Environ(), asGolyze+"=1", "TMPDIR="+dir, "GOTMPDIR=", "GOENV="+filepath.Join(dir, "none"))
			out, err := golyze.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := golyze.Start(); err != nil {
				t.Fatal(err)
			}
			defer time.AfterFunc(20*time.Second, func() { _ = golyze.Process.Kill() }).Stop()
			if _, err := io.ReadFull(out, make([]byte, len("started\n"))); err != nil {
				t.Fatal(err)
			}
			if err := golyze.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = golyze.Wait()
			if status := golyze.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != sig {
				t.Errorf("ended with %v, want %v", golyze.ProcessState, sig)
			}
			left(t, dir)
		})
	}
}

// Load leaves no command running that could keep its temporary files.
func TestLoadCgoLeavesNoTemporaryFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	root, temp := t.TempDir(), t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n",
		"a/a.go": cgoSource("a"),
	})
	t.Setenv("TMPDIR", temp)
	t.Setenv("GOTMPDIR", "")
	// Empty, so that go list has to build and loses to the cgo tool, which
	// kills it.
	o := Options{Dir: root, Env: Env(map[string]string{"CGO_ENABLED": "1", "GOCACHE": t.TempDir()}), Patterns: []string{"./..."}}
	g, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	g.StopCgo()
	entries, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		t.Errorf("left in the temporary directory: %s", e.Name())
	}
}
