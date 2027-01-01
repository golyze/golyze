package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cache"
)

// TestLostEntries takes each kind of entry from the cache, as cache.Trim does
// with those that runs without changes do not read, or damages it, and checks that
// runs after an edit give the issues of a run with an empty one.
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
	edits := []struct {
		name, file, src string
		lists           bool
	}{
		{"body", "a/a.go", "package a\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(\"x\"); strings.ToLower(\"y\") }\n", false},
		{"body beside cgo", "c/d.go", "package c\n\nimport \"strings\"\n\nfunc F() { strings.ToUpper(M[1]); strings.ToLower(\"y\") }\n", false},
		// The line is known only from the run before the entries went.
		{"embed line dropped", "e/e.go", strings.Replace(embeds, "//go:embed d.txt\n", "", 1), true},
	}
	// The issues after each edit with an empty cache, which every case compares with.
	fresh := make([][]string, len(edits))
	dir := t.TempDir()
	writeTree(t, dir, files)
	for i, edit := range edits {
		writeTree(t, dir, map[string]string{edit.file: edit.src})
		fresh[i], _ = lintTree(t, dir, t.TempDir())
	}
	for _, tc := range []struct {
		name, kind string
		lose       func(dir string) error
	}{
		{"run", "run", os.RemoveAll},
		{"listing", "listing", os.RemoveAll},
		{"headers", "headers", os.RemoveAll},
		{"dirnames", "dirnames", os.RemoveAll},
		{"pkg", "pkg", os.RemoveAll},
		{"_cgo", "_cgo", os.RemoveAll},
		{"all but run", "all but run", os.RemoveAll},
		// TestDamagedEntry of internal/cache has the other kinds one by one.
		{"damaged _cgo", "_cgo", flipBits},
		{"damaged all but run", "all but run", flipBits},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
				if k.Name() == tc.kind || tc.kind == "all but run" && k.Name() != "run" {
					lost++
					if err := tc.lose(filepath.Join(cacheDir, k.Name())); err != nil {
						t.Fatal(err)
					}
				}
			}
			if lost == 0 {
				t.Fatalf("the run stored no %s", tc.kind)
			}
			for i, edit := range edits {
				writeTree(t, dir, map[string]string{edit.file: edit.src})
				got, log := lintTree(t, dir, cacheDir)
				if !slices.Equal(got, fresh[i]) {
					t.Errorf("%s: got %q, want %q as with an empty cache\n%s", edit.name, got, fresh[i], log)
				}
				if edit.lists && strings.Contains(log, "reused the package listing") {
					t.Errorf("%s: the package listing is out of date\n%s", edit.name, log)
				}
			}
		})
	}
}

// flipBits damages every file in dir by a letter, where it has text. Of cgo's output
// only what golyze reads is damaged, and not the headers beside it.
func flipBits(dir string) error {
	flipped := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(dir) == "_cgo" && filepath.Ext(path) != ".go" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, c := range b {
			if c >= 'a' && c <= 'z' && i >= len(b)/2 {
				b[i] ^= 1
				flipped++
				break
			}
		}
		return os.WriteFile(path, b, 0o644)
	})
	if err == nil && flipped == 0 {
		return fmt.Errorf("nothing to damage in %s", dir)
	}
	return err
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
