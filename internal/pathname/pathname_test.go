package pathname

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBelow(t *testing.T) {
	for _, c := range []struct {
		dir, path, rel string
		ok             bool
	}{
		{"/a", "/a", ".", true},
		{"/a", "/a/b/c", "b/c", true},
		{"/a", "/ab", "", false},
		{"/a", "/", "", false},
		{"/a", "/a/..b", "..b", true},
		{"/a", "/a/../b", "", false},
		{"/", "/a", "a", true},
		{"/a", "b", "", false},
		{".", "b", "b", true},
	} {
		rel, ok := Below(filepath.FromSlash(c.dir), filepath.FromSlash(c.path))
		if filepath.ToSlash(rel) != c.rel || ok != c.ok {
			t.Errorf("Below(%q, %q) = %q, %v, want %q, %v", c.dir, c.path, rel, ok, c.rel, c.ok)
		}
		if got := Within(filepath.FromSlash(c.dir), filepath.FromSlash(c.path)); got != c.ok {
			t.Errorf("Within(%q, %q) = %v", c.dir, c.path, got)
		}
	}
}

func TestLinks(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(top, filepath.FromSlash(name)) }
	if err := os.MkdirAll(at("dir/sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at("dir/file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"link": "dir", "dir/other": "file", "dangling": "nowhere"} {
		if err := os.Symlink(to, at(link)); err != nil {
			t.Skip(err)
		}
	}
	for _, c := range []struct{ path, real, parent, resolved string }{
		{"dir/file", "dir/file", "dir/file", "dir/file"},
		{"link/sub", "dir/sub", "dir/sub", "dir/sub"},
		{"link/other", "dir/file", "dir/other", "dir/file"},
		{"link/new", "link/new", "dir/new", "dir/new"},
		{"link/new/file", "link/new/file", "link/new/file", "dir/new/file"},
		{"dangling", "dangling", "dangling", "dangling"},
	} {
		if got := Real(at(c.path)); got != at(c.real) {
			t.Errorf("Real(%s) = %s, want %s", c.path, got, c.real)
		}
		if got := RealParent(at(c.path)); got != at(c.parent) {
			t.Errorf("RealParent(%s) = %s, want %s", c.path, got, c.parent)
		}
		if got := Resolved(at(c.path)); got != at(c.resolved) {
			t.Errorf("Resolved(%s) = %s, want %s", c.path, got, c.resolved)
		}
	}
	if !Same(at("link/file"), at("dir/other")) || Same(at("link"), at("dir/file")) || Same(at("nowhere"), at("nowhere")) {
		t.Error("Same does not go by the files that the names lead to")
	}
	if !IsLink(at("dangling")) || IsLink(at("link/file")) || IsLink(at("nowhere")) {
		t.Error("IsLink does not go by the last name alone")
	}
	if got := In(top, "a"); got != at("a") {
		t.Errorf("In(top, a) = %s", got)
	}
	if got := In(top, at("a")); got != at("a") {
		t.Errorf("In(top, /…/a) = %s", got)
	}
}
