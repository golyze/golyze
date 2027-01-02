package load

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWalkListed(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":              "module example.com/m\n\nignore ./gen\n",
		"a/a.go":              "package a\n",
		"gen/g.go":            "package gen\n",
		"a/testdata/t.go":     "package t\n",
		"a/_b/b.go":           "package b\n",
		"nested/go.mod":       "module example.com/n\n",
		"nested/n.go":         "package n\n",
		"testdata/start/s.go": "package s\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("a", filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	for start, want := range map[string][]string{
		".":        {"a/a.go", "go.mod", "link"},
		"testdata": {"testdata/start/s.go"},
		"link":     {"link/a.go"},
		"gen":      nil,
		"gone":     nil,
	} {
		var got []string
		_ = WalkListed(root, filepath.Join(root, start), func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(root, path)
				got = append(got, filepath.ToSlash(rel))
			}
			return nil
		})
		if !slices.Equal(got, want) {
			t.Errorf("from %s: %q, want %q", start, got, want)
		}
	}
	// Modules that golyze only looks for can have a go.mod that go refuses.
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("modul example.com/m\n\nignore ./gen\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if Ignores(root)(filepath.Join(root, "gen")) {
		t.Error("a go.mod with a syntax error has directories ignored")
	}
}
