package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A commit without a parent stands for a git show that fails: the listed
// commits all modify a file that their parent has.
func TestReplayEditOfReportsFailedShow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "a.go"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-qm", "a"},
	} {
		if _, err := gitOut(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := replayEditOf(dir, commitFile{"HEAD", "a.go"}); ok || err == nil {
		t.Errorf("got ok %v and error %v, want the error of git show", ok, err)
	}
}
