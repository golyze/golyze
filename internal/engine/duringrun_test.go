package engine

import (
	"bytes"
	"errors"
	"go/build"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// onLog calls do at the first line of the log that has text.
type onLog struct {
	bytes.Buffer
	text string
	do   func()
}

func (l *onLog) Write(p []byte) (int, error) {
	if l.do != nil && strings.Contains(string(p), l.text) {
		l.do()
		l.do = nil
	}
	return l.Buffer.Write(p)
}

// The configuration is read before golyze builds itself with the Go rules, which takes
// long enough to edit it.
func TestConfigurationChangedBeforeTheRun(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26\n", "m.go": "package m\n\nfunc F(s []int) []int {\n\treturn append(s)\n}\n",
		".golyze.yaml": "extends: [./a.yaml, ./b.yaml]\n", "a.yaml": "rules: {govet/assign: error}\n", "b.yaml": "rules: {govet/appends: off}\n",
	})
	read := func() *config.Config {
		c, err := config.Load(filepath.Join(dir, config.FileName), Presets)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	lint := func(c *config.Config) int {
		res, err := Run(Options{Dir: dir, CacheDir: cacheDir, Config: c, Configs: config.Every(c)})
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Issues)
	}
	before := read()
	writeTree(t, dir, map[string]string{"b.yaml": "rules: {govet/appends: error}\n"})
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "b.yaml"), old, old); err != nil {
		t.Fatal(err)
	}
	if got := lint(before); got != 0 {
		t.Errorf("%d findings with the configuration as it was read, want none", got)
	}
	if got := lint(read()); got != 1 {
		t.Errorf("%d findings in the next run, want that of the rule which is on now", got)
	}
}

func TestInputChangedDuringTheRun(t *testing.T) {
	const appends = "package m\n\nfunc F(s []int) []int {\n\treturn append(s)\n}\n"
	const on, off = "extends: [golyze:recommended]\n", "extends: [golyze:recommended]\nrules:\n  govet/appends: off\n"
	tests := map[string]struct {
		files    map[string]string
		change   func(dir string) error
		from, to []string
	}{
		"file added": {
			files: map[string]string{"a/a.go": "package a\n"},
			change: func(dir string) error {
				return os.WriteFile(filepath.Join(dir, "a", "new.go"), []byte(appends[:8]+"a"+appends[9:]), 0o644)
			},
			to: []string{"govet/appends"},
		},
		"configuration": {
			files:  map[string]string{"m.go": appends, ".golyze.yaml": off},
			change: func(dir string) error { return os.WriteFile(filepath.Join(dir, ".golyze.yaml"), []byte(on), 0o644) },
			to:     []string{"govet/appends"},
		},
		"configuration deleted": {
			files:  map[string]string{"m.go": appends, ".golyze.yaml": off},
			change: func(dir string) error { return os.Remove(filepath.Join(dir, ".golyze.yaml")) },
			to:     []string{"govet/appends"},
		},
		"go line": {
			files: map[string]string{
				"m.go":         "package m\n\nfunc F() {\n\tfor _, i := range []int{1} {\n\t\tgo func() { println(i) }()\n\t}\n}\n",
				".golyze.yaml": "rules:\n  govet/loopclosure: error\n",
			},
			change: func(dir string) error {
				return os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.21\n"), 0o644)
			},
			to: []string{"govet/loopclosure"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			tt.files["go.mod"] = "module example.com/m\n\ngo 1.26\n"
			writeTree(t, dir, tt.files)
			lint := func(cacheDir string, log *onLog) ([]string, bool) {
				o := Options{Dir: dir, CacheDir: cacheDir, Configs: config.Nearest(Presets)}
				if log != nil {
					o.Log = log
				}
				res, err := Run(o)
				if err != nil {
					t.Fatal(err)
				}
				var rules []string
				for _, is := range res.Issues {
					rules = append(rules, is.Rule)
				}
				return rules, len(res.Errors) > 0
			}
			log := &onLog{text: "listed ", do: func() {
				if err := tt.change(dir); err != nil {
					t.Error(err)
				}
			}}
			if got, _ := lint(cacheDir, log); !slices.Equal(got, tt.from) {
				t.Errorf("run with the change: %q, want %q", got, tt.from)
			}
			got, failed := lint(cacheDir, nil)
			fresh, freshFailed := lint("", nil)
			if !slices.Equal(got, fresh) || failed != freshFailed {
				t.Errorf("next run: %q, failed %v; without the cache %q, %v", got, failed, fresh, freshFailed)
			}
			if !slices.Equal(got, tt.to) {
				t.Errorf("next run: %q, want %q", got, tt.to)
			}
			again := &onLog{}
			lint(cacheDir, again)
			if !strings.Contains(again.String(), "no change since the last run") {
				t.Errorf("a third run lints again:\n%s", again)
			}
		})
	}
}

func TestFixesOfAnotherTextWithTheSameStamp(t *testing.T) {
	const before, after = "package m\n\nfunc F(x int) int {\n\tx = x\n\treturn x\n}\n", "package m\n\nfunc F(x int) int {\n\tx-=10\n\treturn x\n}\n"
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.26\n", "m.go": before})
	name := filepath.Join(dir, "m.go")
	fi, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	old := fi.ModTime().AddDate(0, -1, 0)
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	o := Options{Dir: dir, CacheDir: cacheDir, Configs: config.Nearest(Presets)}
	run := func() int {
		res, err := Run(o)
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Issues)
	}
	if n := run(); n != 1 {
		t.Fatalf("%d findings, want 1", n)
	}
	if err := os.WriteFile(name, []byte(after), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, old, old); err != nil {
		t.Fatal(err)
	}
	if n := run(); n != 1 {
		t.Errorf("%d findings with the same size and time, want that of the cache", n)
	}
	o.Fixes = true
	if n := run(); n != 0 {
		t.Errorf("%d findings to fix, want none", n)
	}
}

// The file is replaced after golyze read it, by one with an older time.
func TestFixesOfATextThatIsReplacedDuringTheRun(t *testing.T) {
	const before, after = "package m\n\nfunc F(x int) int {\n\tx = x\n\treturn x\n}\n", "package m\n\nfunc F(x int) int {\n\t// xx xxxx\n\treturn x\n}\n"
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.26\n", "m.go": before})
	name := filepath.Join(dir, "m.go")
	replaced := false
	res, err := Run(Options{Dir: dir, CacheDir: t.TempDir(), Configs: config.Nearest(Presets), Fixes: true, Log: &onLog{text: "listed ", do: func() {
		if replaced {
			return
		}
		replaced = true
		old := time.Now().AddDate(0, -1, 0)
		if err := errors.Join(os.WriteFile(name, []byte(after), 0o644), os.Chtimes(name, old, old)); err != nil {
			t.Error(err)
		}
	}}})
	if err != nil || !replaced {
		t.Fatalf("replaced %v, error %v", replaced, err)
	}
	if len(res.Issues) > 0 {
		t.Errorf("findings about the text before: %v", res.Issues)
	}
}

// A file is saved after golyze hashed it and before golyze reads it again, and
// later gets its old text back.
func TestFileSavedBetweenItsHashAndTheAnalysis(t *testing.T) {
	const a, printsNumber = "package a\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/m/d\"\n)\n\n", "func A() { fmt.Printf(\"%d\", d.F()) }\n"
	base := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.26\n", "a/a.go": a + printsNumber, ".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  govet/printf: error\n",
		"d/d.go": "package d\n\nfunc F() int { return 0 }\n", "d/d_test.go": "package d_test\n\nimport _ \"example.com/m/d\"\n",
	}
	tests := map[string]struct{ before, during map[string]string }{
		"of the package": {
			before: map[string]string{"a/a.go": base["a/a.go"] + "\nfunc B(x int) int { return x }\n"},
			during: map[string]string{"a/a.go": base["a/a.go"] + "\nfunc B(x int) int { x = x; return x }\n"},
		},
		"of a dependency": {
			before: map[string]string{"d/d.go": base["d/d.go"] + "\nfunc G() {}\n"},
			during: map[string]string{"d/d.go": "package d\n\nfunc F() string { return \"\" }\n\nfunc G() {}\n"},
		},
		"of a dependency whose entry holds": {
			before: map[string]string{"a/a.go": base["a/a.go"] + "\nfunc B() {}\n"},
			during: map[string]string{"d/d.go": "package d\n\nfunc F() string { return \"\" }\n"},
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			run := func(cacheDir string, log *onLog) []report.Issue {
				o := Options{Dir: dir, CacheDir: cacheDir, Configs: config.Nearest(Presets)}
				if log != nil {
					o.Log = log
				}
				res, err := Run(o)
				if err != nil {
					t.Fatal(err)
				}
				return res.Issues
			}
			writeTree(t, dir, base)
			run(cacheDir, nil)
			// The listing is reused, so that nothing has the texts in memory.
			writeTree(t, dir, tt.before)
			log := &onLog{text: "looked up ", do: func() { writeTree(t, dir, tt.during) }}
			if got := run(cacheDir, log); len(got) == 0 {
				t.Fatalf("the run did not read the new text:\n%s", log)
			}
			for _, state := range []map[string]string{tt.during, base, tt.before} {
				writeTree(t, dir, state)
				if got, fresh := run(cacheDir, nil), run("", nil); !sameIssues(got, fresh) {
					t.Errorf("cached: %v\nwithout the cache: %v", got, fresh)
				}
			}
		})
	}
}

// What was parsed beside the listing is of the text before, and neither the size
// nor the modification time tells.
func TestVerifyTellsTheTextThatWasParsed(t *testing.T) {
	const before, after = "package a\n\nvar A = 1\n", "package a\n\nvar A = 2\n"
	dir := t.TempDir()
	name := filepath.Join(dir, "a.go")
	old := time.Now().Add(-time.Hour)
	save := func(text string) {
		t.Helper()
		if err := errors.Join(os.WriteFile(name, []byte(text), 0o644), os.Chtimes(name, old, old)); err != nil {
			t.Fatal(err)
		}
	}
	for _, saved := range []bool{false, true} {
		save(before)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		ctxt := build.Default
		// Preparse asks for the path once it has read the file. Without the wait,
		// Parse can be first and read the file itself.
		read := make(chan struct{})
		ctxt.JoinPath = func(elem ...string) string {
			close(read)
			return filepath.Join(elem...)
		}
		fset := token.NewFileSet()
		pre := check.StartPreparse(fset, &ctxt, 1, func(fn func(string, []fs.DirEntry)) { fn(dir, entries) })
		<-read
		u := &check.Unit{Pkg: &load.Package{Sources: []string{name}}, Mode: check.ModeFull}
		check.Parse(check.Options{Fset: fset, Preparse: pre}, u)
		if saved {
			save(after)
		}
		f := newFiles(nil)
		f.start = time.Now()
		f.hash(name)
		f.verify([]string{name}, u.Texts)
		if got := f.changedFile() != ""; got != saved {
			t.Errorf("saved after it was parsed: %v, noted: %v", saved, got)
		}
	}
}
