package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/worker"
)

// keptEnv makes the test binary a golyze that keeps so many binaries.
const keptEnv = "GOLYZE_TEST_KEPT"

func init() {
	if n, err := strconv.Atoi(os.Getenv(keptEnv)); err == nil {
		worker.Kept = n
		_, file, _, _ := runtime.Caller(0)
		engine.SourceDir = func() string { return filepath.Join(filepath.Dir(file), "..", "..") }
		os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
	}
}

// golyze runs that golyze in dir and returns what it printed.
func golyze(t *testing.T, dir string, args ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), keptEnv+"=2")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if code := cmd.ProcessState.ExitCode(); code != 1 || cachetest.Untimed(stderr.String()) != "" {
		t.Errorf("golyze %s: %v:\n%s%s", strings.Join(args, " "), err, out, stderr.String())
	}
	return summarized(string(out))
}

// ageCache makes every entry one that was last used so long ago.
func ageCache(t *testing.T, dir string, d time.Duration) {
	t.Helper()
	at := time.Now().Add(-d)
	var paths []string
	if err := filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		// The version of a build with Go rules is in the time of its binary.
		if filepath.Base(path) == "golyze" {
			continue
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForLocks waits until no process holds an entry of the cache dir, and fails when
// one still does after a while. That its temporary files are gone does not tell: a
// golyze that ends itself removes them first, and has its locks until the system has
// taken the process down.
func waitForLocks(t *testing.T, dir string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "lock" {
			return nil // what is gone meanwhile is held by nobody
		}
		held, err := cache.Lock(path, max(0, time.Until(deadline)))
		if err == nil {
			_ = held.Close()
		} else if !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("a process is left that uses %s: %v", path, err)
		}
		return nil
	})
}

// checkRemoval fails when old entries stay in the cache dir. A new kind of
// entry belongs in internal/cache/kinds.go.
func checkRemoval(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return
	}
	waitForLocks(t, dir)
	ageCache(t, dir, 6*24*time.Hour)
	_ = os.Remove(filepath.Join(dir, "golyze-trim.txt")) // the last run did not finish, perhaps
	cache.Trim(dir, time.Hour)
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Error(err)
		} else if rel, _ := filepath.Rel(dir, path); !d.IsDir() && rel != "golyze-trim.txt" && filepath.Base(rel) != "lock" {
			t.Errorf("golyze stored %s, and never removes it: see internal/cache/kinds.go", rel)
		}
		return nil
	})
}

func goRule(text string) string {
	return `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "` + text + `")
	return nil, nil
}}}
`
}

func binaries(t *testing.T, cacheDir string) []string {
	t.Helper()
	bins, err := filepath.Glob(filepath.Join(cacheDir, "worker", "*", "golyze"))
	if err != nil {
		t.Fatal(err)
	}
	return bins
}

func TestCacheRemoval(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	t.Setenv("CGO_ENABLED", "1")
	files := goRuleFiles(t, goRule("text 0"))
	maps.Copy(files, map[string]string{
		".golyze.yaml": "rules:\n  local/r: error\n",
		"tagged.go":    "//go:build !never\n\npackage main\n",
		"c/c.go":       "package c\n\n// enum { A = 1, B = 2 };\nimport \"C\"\n\nvar M = map[int]string{C.A: \"a\", C.B: \"b\"}\n",
	})
	module(t, files)
	// As a user can write it. The go command and cgo run in other directories.
	cacheDir, err := filepath.Abs("cache")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLYZE_CACHE", "cache")
	t.Cleanup(func() { checkRemoval(t, cacheDir) })
	lint := func(text string, args ...string) {
		t.Helper()
		out := golyze(t, ".", append([]string{"run", "--format", "text"}, args...)...)
		if want := "main.go:1:9: " + text + " (local/r)\n"; out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	}

	lint("text 0")
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, e := range entries {
		kinds = append(kinds, e.Name())
	}
	// The module has no dependency for which "answers" would be stored.
	if want := []string{"_cgo", "dirnames", "golyze-trim.txt", "headers", "listing", "pkg", "run", "worker"}; !slices.Equal(kinds, want) {
		t.Errorf("one run stored %q, want each other kind of entry, %q", kinds, want)
	}

	// The binaries used last stay, and are not built again.
	for _, text := range []string{"text 1", "text 2", "text 3"} {
		put(t, map[string]string{".golyze/rules/rules.go": goRule(text)})
		lint(text)
	}
	bins := binaries(t, cacheDir)
	if len(bins) != 2 {
		t.Errorf("%d binaries are left, want 2", len(bins))
	}
	built := func() (at []time.Time) {
		for _, bin := range bins {
			fi, err := os.Stat(bin)
			if err != nil {
				t.Fatal(err)
			}
			at = append(at, fi.ModTime())
		}
		return at
	}
	before := built()
	put(t, map[string]string{".golyze/rules/rules.go": goRule("text 2")})
	lint("text 2")
	if !slices.Equal(binaries(t, cacheDir), bins) || !slices.Equal(built(), before) {
		t.Error("going back to the text before built again")
	}

	// A run without the cache still stores its binary, and removes only one
	// that is too many.
	ageCache(t, cacheDir, 6*24*time.Hour)
	results, err := filepath.Glob(filepath.Join(cacheDir, "pkg", "*", "*"))
	if err != nil || len(results) == 0 {
		t.Fatalf("no results: %v", err)
	}
	put(t, map[string]string{".golyze/rules/rules.go": goRule("text 4")})
	lint("text 4", "--no-cache")
	if got, _ := filepath.Glob(filepath.Join(cacheDir, "pkg", "*", "*")); !slices.Equal(got, results) {
		t.Errorf("--no-cache left %d results of %d", len(got), len(results))
	}
	if n := len(binaries(t, cacheDir)); n != 2 {
		t.Errorf("--no-cache left %d binaries, want 2", n)
	}

	// Runs with it remove them, each for a moment, and cgo's output is made again.
	lint("text 4")
	for range 100 {
		if fi, err := os.Stat("cache/golyze-trim.txt"); err != nil {
			t.Fatal(err)
		} else if fi.Size() == 0 {
			break
		}
		lint("text 4")
	}
	if n := len(binaries(t, cacheDir)); n != 1 {
		t.Errorf("%d binaries are left, want the one in use", n)
	}
	for _, path := range results {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("%s is left", path)
		}
	}
	if err := os.RemoveAll(filepath.Join(cacheDir, "_cgo")); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"main.go": "package main\n\nimport \"example.com/m/c\"\n\nfunc main() { println(c.M[1]) }\n"})
	lint("text 4")
}

// Runs that remove each other's binaries report what they do without a cache.
func TestParallelRunsWithGoRules(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	files := goRuleFiles(t, goRule("text"))
	module(t, nil)
	cacheDir := os.Getenv("GOLYZE_CACHE")
	var wg sync.WaitGroup
	for m := range 4 {
		dir := fmt.Sprintf("m%d", m)
		if m == 3 {
			dir = "m0" // two runs build the same binary
		} else {
			for name, src := range files {
				put(t, map[string]string{filepath.Join(dir, name): src})
			}
		}
		wg.Go(func() {
			for i := range 2 {
				text := "text"
				if m < 3 && m > 0 {
					text = fmt.Sprintf("text %d", i)
					if err := os.WriteFile(filepath.Join(dir, ".golyze/rules/rules.go"), []byte(goRule(text)), 0o644); err != nil {
						t.Error(err)
						return
					}
				}
				want := "main.go:1:9: " + text + " (local/r)\n"
				for _, args := range [][]string{{"run", "--format", "text"}, {"run", "--format", "text", "--no-cache"}} {
					if got := golyze(t, dir, args...); got != want {
						t.Errorf("%s, %q: got %q, want %q", dir, args, got, want)
					}
				}
			}
		})
	}
	wg.Wait()
	// While others start, their binaries stay.
	put(t, map[string]string{"m0/.golyze/rules/rules.go": goRule("last")})
	golyze(t, "m0", "run", "--format", "text")
	if n := len(binaries(t, cacheDir)); n > 2 {
		t.Errorf("%d binaries are left, want at most 2", n)
	}
}

// waits makes a rule of callRule wait, once in each process, until the test has
// looked at the cache.
func waits(rule string) string {
	rule = strings.Replace(rule, "\t\"go/ast\"\n", "\t\"fmt\"\n\t\"go/ast\"\n\t\"os\"\n\t\"path/filepath\"\n\t\"sync\"\n\t\"time\"\n", 1)
	rule = strings.Replace(rule, "\tfor _, f", "\twait()\n\tfor _, f", 1)
	return rule + `
var wait = sync.OnceFunc(func() {
	if os.Getenv("GOLYZE_HELD_FILE") != "" {
		panic("what golyze starts gets the file that holds its binary")
	}
	at := filepath.Join(os.Getenv("TEST_WAIT"), fmt.Sprint(os.Getpid()))
	if err := os.WriteFile(at, nil, 0o644); err != nil {
		panic(err)
	}
	for range 6000 {
		if _, err := os.Stat(at); err != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	panic("the test did not go on")
})
`
}

// Whatever a run has started or is going to read stays, however old it is when
// others remove what they can: each golyze with Go rules, and for --new the
// copy of the repository.
func TestRemovalDuringRuns(t *testing.T) {
	const on = "rules:\n  local/call: error\n"
	bin := goRuleModule(t, waits(callRule("println", "at the root")))
	// As a user can write it. The copy of the repository has no cache of its own.
	cacheDir, err := filepath.Abs("cache")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLYZE_CACHE", "cache")
	t.Cleanup(func() { checkRemoval(t, cacheDir) })
	files := map[string]string{
		".gitignore":   "cache\n",
		".golyze.yaml": on, "main.go": "package main\n\nfunc main() { println(1) }\n",
		"a/.golyze.yaml": on, "a/a.go": "package a\n\nfunc F() { print(1) }\n",
	}
	maps.Copy(files, rulesIn(t, "a", waits(callRule("print", "in a"))))
	put(t, files)
	git(t, "init", "-q")
	git(t, "add", "-A")
	git(t, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "base")
	put(t, map[string]string{"new.go": "package main\n\nfunc G() { println(2) }\n", "a/new.go": "package a\n\nfunc G() { print(2) }\n"})
	waiting := t.TempDir()
	t.Setenv("TEST_WAIT", waiting)

	want := func(what string, golyzes int, want string, args ...string) {
		t.Helper()
		for _, kind := range []string{"run", "pkg"} { // so that the rules run
			if err := os.RemoveAll(filepath.Join(cacheDir, kind)); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.CommandContext(t.Context(), bin, append([]string{"run", "--format", "text"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(ended)
		}()
		seen, copies := 0, 0
		for running := true; running; {
			select {
			case <-ended:
				running = false
			case <-time.After(10 * time.Millisecond):
			}
			at, err := os.ReadDir(waiting)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range at {
				seen++
				ageCache(t, cacheDir, 6*24*time.Hour)
				building, _ := filepath.Glob(filepath.Join(cacheDir, "worker", ".tmp-*"))
				for _, dir := range building { // no build takes days
					_ = os.Chtimes(dir, time.Now(), time.Now())
				}
				_ = os.Remove(filepath.Join(cacheDir, "golyze-trim.txt"))
				cache.Trim(cacheDir, time.Hour)
				cache.Worker.KeepLast(cacheDir, "", 1)
				if roots, _ := filepath.Glob(filepath.Join(cacheDir, "changed", "*", "root")); len(roots) > 0 {
					copies++
				}
				if err := os.Remove(filepath.Join(waiting, e.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
		if code := cmd.ProcessState.ExitCode(); code != 1 || summarized(stdout.String()) != want {
			t.Errorf("%s: exit %d\n%swant\n%s%s", what, code, &stdout, want, &stderr)
		}
		if seen != golyzes || copies != max(0, golyzes-2) {
			t.Errorf("%s: %d golyzes ran the rules, %d of them with a copy of the repository; want %d", what, seen, copies, golyzes)
		}
	}
	want("two rule modules", 2, "a/a.go:3:12: in a (local/call)\na/new.go:3:12: in a (local/call)\nmain.go:3:15: at the root (local/call)\nnew.go:3:12: at the root (local/call)\n")
	want("--new", 4, "a/new.go:3:12: in a (local/call)\nnew.go:3:12: at the root (local/call)\n2 new since HEAD (2 existing not shown)\n", "--new=HEAD")
	caches := 0
	if err := filepath.WalkDir(".", func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "worker" {
			caches++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if caches != 1 {
		t.Errorf("%d directories with binaries, want one", caches)
	}
}

// CI services that save only directories of the project need the cache there.
func TestCacheInsideTheModule(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	module(t, map[string]string{
		"go.mod": goMod, "a.go": "package m\n",
		"c/c.go": "package c\n\n// enum { A = 1 };\nimport \"C\"\n\nvar V = C.A\n",
	})
	t.Setenv("GOLYZE_CACHE", "cache")
	for i := range 3 {
		put(t, map[string]string{"a.go": fmt.Sprintf("package m\n\nvar V = %d\n", i)})
		wantOutcome(t, 0, "golyze: pass: 0 findings in 2 packages")
	}
	if out, err := exec.Command("go", "build", "./...").CombinedOutput(); err != nil {
		t.Errorf("go build ./...: %v\n%s", err, out)
	}
}
