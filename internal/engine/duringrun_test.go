package engine

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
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
