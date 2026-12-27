package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/cachetest"
)

// TestLostEntries takes each kind of entry from the cache, as cache.Trim does
// with those that runs without changes do not read, and checks that runs after
// an edit give the issues of a run with an empty one.
func TestLostEntries(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	embeds := "package e\n\nimport _ \"embed\"\n\n//go:embed d.txt\nvar D string\n"
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  staticcheck/SA4017: error\n",
		"a/a.go":       "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\") }\n",
		"b/b.go":       "//go:build !never\n\npackage b\n\nimport \"example.com/m/a\"\n\nfunc G() { a.F() }\n",
		"c/c.go":       "package c\n\n// enum { A = 1, B = 2 };\nimport \"C\"\n\nvar M = map[int]string{C.A: \"a\", C.B: \"b\"}\n",
		"c/d.go":       "package c\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(M[1]) }\n",
		"e/e.go":       embeds,
		"e/d.txt":      "d\n",
	}
	for _, kind := range []string{"run", "listing", "headers", "dirnames", "pkg", "_cgo", "all but run"} {
		t.Run(kind, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, files)
			// A run reads a file again that is as new as the last run.
			old := time.Now().Add(-time.Hour)
			for name := range files {
				if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
					t.Fatal(err)
				}
			}
			first, _ := lintTree(t, dir, cacheDir)
			if len(first) == 0 {
				t.Fatal("no issues to compare")
			}
			kinds, err := os.ReadDir(cacheDir)
			if err != nil {
				t.Fatal(err)
			}
			lost := 0
			for _, k := range kinds {
				if k.Name() == kind || kind == "all but run" && k.Name() != "run" {
					lost++
					if err := os.RemoveAll(filepath.Join(cacheDir, k.Name())); err != nil {
						t.Fatal(err)
					}
				}
			}
			if lost == 0 {
				t.Fatalf("the run stored no %s", kind)
			}
			for _, edit := range []struct {
				name, file, src string
				lists           bool
			}{
				{"body", "a/a.go", "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\"); strings.ToLower(\"y\") }\n", false},
				{"body beside cgo", "c/d.go", "package c\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(M[1]); strings.ToLower(\"y\") }\n", false},
				// The line is known only from the run before the entries went.
				{"embed line dropped", "e/e.go", strings.Replace(embeds, "//go:embed d.txt\n", "", 1), true},
			} {
				writeTree(t, dir, map[string]string{edit.file: edit.src})
				_, log := cachetest.Check(t, edit.name, cacheDir, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) })
				if edit.lists && strings.Contains(log, "reused the package listing") {
					t.Errorf("%s: the package listing is out of date\n%s", edit.name, log)
				}
			}
		})
	}
}

// The parse of cgo's output starts after the lookup, so a run marks it as used
// there, whether or not the package is computed again.
func TestCgoOutputIsMarked(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [golyze:recommended]\n",
		"a/a.go":       "package a\n",
		"c/c.go":       "package c\n\n// enum { A = 1 };\nimport \"C\"\n\nvar A = C.A\n",
	})
	lintTree(t, dir, cacheDir)
	outputs, err := filepath.Glob(filepath.Join(cache.Cgo.In(cacheDir), strings.Repeat("?", 32)))
	if err != nil || len(outputs) != 1 {
		t.Fatalf("%q, %v", outputs, err)
	}
	old, err := os.Stat(outputs[0])
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{"a/a.go": "package a\n\nvar A int\n"})
	lintTree(t, dir, cacheDir)
	if now, err := os.Stat(outputs[0]); err != nil || !now.ModTime().After(old.ModTime()) {
		t.Errorf("not marked: %v", err)
	}
}

// A run that computes no package does not need cgo's output. Where that is gone,
// the run must not leave the processes behind that make it again.
func TestNoCgoLeftBehind(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, cacheDir := t.TempDir(), t.TempDir()
	c := "package c\n\n// enum { A = 1 };\nimport \"C\"\n\nvar A = C.A\n"
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [golyze:recommended]\n",
		"a/a.go":       "package a\n",
		"c/c.go":       c,
	})
	lintTree(t, dir, cacheDir)
	output := cache.Cgo.In(cacheDir)
	if err := os.RemoveAll(output); err != nil {
		t.Fatal(err)
	}
	// The same contents, saved again.
	later := time.Now().Add(time.Second)
	if err := os.Chtimes(filepath.Join(dir, "a/a.go"), later, later); err != nil {
		t.Fatal(err)
	}
	_, log := lintTree(t, dir, cacheDir)
	if strings.Contains(log, "no change") || strings.Contains(log, "computed") {
		t.Fatalf("not a run that takes every package from the cache:\n%s", log)
	}
	entries, _ := os.ReadDir(output)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Errorf("%s is left, so cgo was still running", e.Name())
		}
	}
}
