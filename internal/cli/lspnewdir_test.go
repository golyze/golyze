package cli

import (
	"path/filepath"
	"testing"
)

func TestLSPFixesInANewDirectory(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: warning\n",
		"m.go":         "package m\n",
	})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	// Two files of one name, in directories of which not even the parents are
	// on disk for the second, must not count as one file.
	paths := []string{filepath.Join(dir, "a/x.go"), filepath.Join(dir, "b/c/x.go")}
	e.opens(paths[0], "package a\n\nvar X interface{}\n")
	e.opens(paths[1], "package c\n\nvar X interface{}\n")
	e.settle()
	for _, path := range paths {
		if n := len(e.actions(path)); n != 1 {
			t.Errorf("%s: %d quick fixes, want 1; shows %q", path, n, e.shows())
		}
		if n := len(e.actions(path, fixAllKind)); n != 1 {
			t.Errorf("%s: %d actions for %s, want 1", path, n, fixAllKind)
		}
	}
}
