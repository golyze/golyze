package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Whether go list or golyze's own lister lists the packages changes from one run to the
// next: a dependency that is not in the module cache yet takes go list.
func TestListersShareResults(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":             "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v1.0.0\n\nreplace example.com/lib => ./lib\n",
		".golyze.yaml":       "rules:\n  staticcheck/SA4017: error\n",
		"a/a.go":             "package a\n\nimport \"example.com/lib\"\n\nfunc F() { lib.F() }\n",
		"a/a_test.go":        "package a\n",
		"lib/go.mod":         "module example.com/lib\n\ngo 1.27\n",
		"lib/lib.go":         "package lib\n\nfunc F() {}\n",
		"lib/lib_test.go":    "package lib\n",
		"lib/never_test.go":  "//go:build never\n\npackage lib\n",
		"lib/never_other.go": "//go:build never\n\npackage lib\n",
	})
	run := loggedRun(t, dir)
	for _, order := range [][]string{{"go", ""}, {"", "go"}} {
		cache := t.TempDir()
		for i, lister := range order {
			t.Setenv("GOLYZE_LISTER", lister)
			_, log := run(cache)
			if computed := strings.Contains(log, "wave 1:"); computed != (i == 0) {
				t.Errorf("listers %q, run %d: computed packages = %v:\n%s", order, i+1, computed, log)
			}
			// It would answer the next run without a listing.
			if err := os.RemoveAll(filepath.Join(cache, "run")); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// go list writes the source of a test main to the Go build cache, which a CI job may
// not keep.
func TestResultIsKeptWithEmptyBuildCache(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n",
		"a/a.go":       "package a\n",
		"a/a_test.go":  "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
	})
	t.Setenv("GOLYZE_LISTER", "go")
	cache, run := t.TempDir(), loggedRun(t, dir)
	goCache := filepath.Join(t.TempDir(), "gocache")
	t.Setenv("GOCACHE", goCache)
	for i := range 2 {
		if err := os.RemoveAll(goCache); err != nil {
			t.Fatal(err)
		}
		_, log := run(cache)
		if kept := strings.Contains(log, "no change since the last run"); kept != (i == 1) {
			t.Errorf("run %d: no change = %v:\n%s", i+1, kept, log)
		}
	}
}
