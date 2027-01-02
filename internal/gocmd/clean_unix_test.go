//go:build unix

package gocmd

import (
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A go command that a signal to golyze ends leaves nothing in the directory for
// temporary files. The go here is a script that leaves its files, as a killed go does.
func TestRunCleanAfterSignal(t *testing.T) {
	const asGolyze = "GOLYZE_TEST_RUNS_GO"
	if os.Getenv(asGolyze) != "" {
		_, err := In{}.RunClean("build")
		t.Fatalf("golyze went on after the signal: %v", err)
	}
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			if signal.Ignored(sig) {
				t.Skip("the signal is ignored")
			}
			dir, temp := t.TempDir(), t.TempDir()
			script := "#!/bin/sh\nmkdir \"$GOTMPDIR/go-build1\"\n: > \"$TMPDIR/cc\"\n: > \"" + dir + "/started\"\nexec sleep 30\n"
			if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			golyze := exec.Command(self, "-test.run=^TestRunCleanAfterSignal$")
			golyze.Env = append(os.Environ(), asGolyze+"=1", "PATH="+dir+":"+os.Getenv("PATH"), "TMPDIR="+temp, "GOTMPDIR=", "GOENV=off")
			if err := golyze.Start(); err != nil {
				t.Fatal(err)
			}
			defer time.AfterFunc(20*time.Second, func() { _ = golyze.Process.Kill() }).Stop()
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					_ = golyze.Process.Kill()
					t.Fatal("go did not start")
				}
			}
			if err := golyze.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = golyze.Wait()
			if status := golyze.ProcessState.Sys().(syscall.WaitStatus); !status.Signaled() || status.Signal() != sig {
				t.Errorf("ended with %v, want %v", golyze.ProcessState, sig)
			}
			if left, err := os.ReadDir(temp); err != nil || len(left) > 0 {
				t.Errorf("left: %v %v", left, err)
			}
		})
	}
}
