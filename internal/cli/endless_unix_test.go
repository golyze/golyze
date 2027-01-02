//go:build unix

package cli

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// git lists a link to a named pipe like any other file, and a read of the pipe waits
// for someone who writes. The name keeps the file out of the build.
func TestLinksToAPipe(t *testing.T) {
	const call = "package shop\n\nimport \"fmt\"\n\nfunc F() { fmt.Sprint() }\n"
	shopRepo(t, map[string]string{"a.go": call})
	pipe := t.TempDir() + "/pipe"
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"x_windows.go", "x_windows_test.go", "x_windows.s", "x_windows.h"} {
		if err := os.Symlink(pipe, name); err != nil {
			t.Fatal(err)
		}
	}
	step := func(name string, want int, args ...string) {
		t.Helper()
		done := make(chan string, 1)
		go func() {
			code, stdout, stderr := run(args...)
			if code == want {
				stdout, stderr = "", ""
			}
			done <- stdout + stderr
		}()
		select {
		case out := <-done:
			if out != "" {
				t.Errorf("%s: want exit code %d:\n%s", name, want, out)
			}
		case <-time.After(time.Minute):
			t.Fatal(name, "still waiting after a minute")
		}
	}
	step("new finding", 1, "run", "--new=main")
	put(t, map[string]string{"a.go": "package shop\n\nfunc F() {}\n"})
	step("finding gone", 0, "run", "--new=main")
	put(t, map[string]string{"a.go": call})
	commitAll(t)
	step("recorded", 0, "baseline", "update")
	commitAll(t)
	put(t, map[string]string{"a.go": "package shop\n\nfunc F() {}\n"})
	step("recorded finding gone", 0, "run")
	step("recorded finding gone from the change", 0, "run", "--new=HEAD")
	step("record", 0, "baseline")
	put(t, map[string]string{"a.go": strings.Replace(call, "package shop", "package store", 1), "shop.go": "package store\n"})
	step("renamed package", 0, "run", "--new=HEAD")
}
