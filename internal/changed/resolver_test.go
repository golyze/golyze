package changed

import (
	"path/filepath"
	"testing"
)

// A message names a file as the user spells the directory, and the tree of the
// reference has its real name.
func TestResolver(t *testing.T) {
	real := filepath.Join(t.TempDir(), "repo")
	link := filepath.Join(t.TempDir(), "link")
	resolved := (&Tree{ran: filepath.Join(real, "a"), typed: filepath.Join(link, "a")}).resolver()
	in := func(root string) string {
		return "see " + filepath.Join(root, "a", "a.go") + " and " + filepath.Join(root, "b.go")
	}
	if got, want := resolved(in(link)), in(real); got != want {
		t.Errorf("resolved %q, want %q", got, want)
	}
}
