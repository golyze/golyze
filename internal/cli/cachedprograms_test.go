package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

// TestCachedPrograms changes what a name in PATH leads to, which leaves PATH and every
// file of the module as they were.
func TestCachedPrograms(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "env", "GOROOT", "GOCACHE").Output()
	if err != nil {
		t.Fatal(err)
	}
	env := strings.Split(strings.TrimSpace(string(out)), "\n")
	goroot := env[0]
	real := filepath.Join(goroot, "bin", "go")
	// These stand for two versions of Go. The second one builds the file for "extra",
	// as a later one builds a file for its version.
	first, second := "#!/bin/sh\nexec '"+real+"' \"$@\"\n", "#!/bin/sh\nGOFLAGS=-tags=extra exec '"+real+"' \"$@\"\n"
	for _, tc := range []struct {
		name string
		// files are below DIR, and PATH is DIR/bin. A value that starts with -> is a link.
		files, change map[string]string
	}{
		{
			"go replaced by another build",
			map[string]string{"bin/go": first, "pkg/tool/": ""},
			map[string]string{"bin/go": second},
		},
		{
			"go links to another installation",
			map[string]string{"bin/go": "->../1/bin/go", "1/bin/go": first, "1/pkg/tool/": "", "2/bin/go": second, "2/pkg/tool/": ""},
			map[string]string{"bin/go": "->../2/bin/go"},
		},
		{
			"directory of go links to another installation",
			map[string]string{"bin": "->go/bin", "go": "->1", "1/bin/go": first, "1/pkg/tool/": "", "2/bin/go": second, "2/pkg/tool/": ""},
			map[string]string{"go": "->2"},
		},
		{
			"version manager picks another installation",
			map[string]string{"bin/go": "#!/bin/sh\n. DIR/version\nexec '" + real + "' \"$@\"\n", "version": "", "2": "->" + goroot},
			map[string]string{"version": "export GOROOT=DIR/2 GOFLAGS=-tags=extra\n"},
		},
		{
			"C compiler installed",
			map[string]string{"bin/go": "->" + real},
			map[string]string{"bin/clang": "#!/bin/sh\n", "bin/gcc": "#!/bin/sh\n"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			put := func(files map[string]string) {
				t.Helper()
				for name, text := range files {
					path := filepath.Join(dir, name)
					err := os.MkdirAll(filepath.Dir(path), 0o755)
					if target, link := strings.CutPrefix(text, "->"); err != nil {
					} else if link {
						_ = os.Remove(path)
						err = os.Symlink(target, path)
					} else if strings.HasSuffix(name, "/") {
						err = os.MkdirAll(path, 0o755)
					} else {
						err = os.WriteFile(path, []byte(strings.ReplaceAll(text, "DIR", dir)), 0o755)
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			put(tc.files)
			const extra = "package m\n\nvar V interface{}\n"
			if err := (cachetest.Files{
				"m/go.mod": goMod, "m/.golyze.yaml": "rules:\n  modernize/any: error\n", "m/a.go": "package m\n",
				"m/extra.go": "//go:build extra\n\n" + extra, "m/c.go": "//go:build cgo && !extra\n\n" + extra,
			}).Write(dir); err != nil {
				t.Fatal(err)
			}
			run := func(cacheDir string) ([]string, string) {
				lines, _ := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, "m"), Args: []string{"-v", "./..."}, Limit: time.Minute, Env: []string{
					keptEnv + "=2", "PATH=" + filepath.Join(dir, "bin"), "GOTOOLCHAIN=local", "GOCACHE=" + env[1], "GOROOT=", "GOFLAGS=", "CC=", "CGO_ENABLED=",
				}}.Run(cacheDir)
				log := strings.Join(lines, "\n")
				return slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, "golyze: ") && strings.Contains(l, "ms ") }), log
			}
			unchanged := func(step string) {
				t.Helper()
				if _, log := run(cache); !strings.Contains(log, "no change since the last run") {
					t.Errorf("%s, a run without a change does not take the last result:\n%s", step, log)
				}
			}
			if lines, _ := cachetest.Check(t, "before", cache, run); strings.Contains(strings.Join(lines, "\n"), "modernize/any") {
				t.Fatalf("the first run has the finding:\n%s", strings.Join(lines, "\n"))
			}
			unchanged("before")
			copied := t.TempDir()
			if err := os.CopyFS(copied, os.DirFS(cache)); err != nil {
				t.Fatal(err)
			}
			put(tc.change)
			lines, _ := cachetest.Check(t, "after", cache, run)
			if !strings.Contains(strings.Join(lines, "\n"), "modernize/any") {
				t.Errorf("no finding after the change:\n%s", strings.Join(lines, "\n"))
			}
			unchanged("after")
			// The run that takes the listing of the run before looks by itself.
			put(map[string]string{"m/a.go": "package m\n\nfunc F() {}\n"})
			cachetest.Check(t, "after an edit, too", copied, run)
		})
	}
}
