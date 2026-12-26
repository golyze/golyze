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

func TestResolverNotUTF8(t *testing.T) {
	real, link := filepath.FromSlash("/real/repo"), filepath.FromSlash("/link/\xff")
	resolved := (&Tree{ran: real, typed: link}).resolver()
	// Another directory, whose name differs only in a byte that is not UTF-8.
	other := filepath.FromSlash("/link/\xfe/b.go")
	got := resolved("see " + filepath.Join(link, "a.go") + " and " + other)
	if want := "see " + filepath.Join(real, "a.go") + " and " + other; got != want {
		t.Errorf("resolved %q, want %q", got, want)
	}
}
