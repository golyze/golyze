package engine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// A pattern leads through a directory that becomes a symbolic link to one with the
// same files.
func TestEmbedThroughLinkWithCache(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":            "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":      "rules:\n  govet/assign: error\n",
		"a/a.go":            "package a\n\nimport _ \"embed\"\n\n//go:embed assets/a.txt\nvar S string\n",
		"a/assets/a.txt":    "x",
		"a/elsewhere/a.txt": "x",
	})
	assets, aside := filepath.Join(dir, "a", "assets"), filepath.Join(dir, "aside")
	said := []string{"a/a.go:5:12 golyze/typecheck pattern assets/a.txt: cannot embed file assets/a.txt: in non-directory assets"}
	for _, step := range []struct {
		name string
		edit func() error
		want []string
	}{
		{"a directory", func() error { return nil }, nil},
		{"a link", func() error { return errors.Join(os.Rename(assets, aside), os.Symlink("elsewhere", assets)) }, said},
		{"a directory again", func() error { return errors.Join(os.Remove(assets), os.Rename(aside, assets)) }, nil},
	} {
		if err := step.edit(); err != nil {
			t.Fatal(err)
		}
		for _, run := range []string{"after the edit", "without a change"} {
			if fresh, _ := cachetest.Check(t, run, cacheDir, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) }); !slices.Equal(fresh, step.want) {
				t.Errorf("%s, %s: got %q, want %q", step.name, run, fresh, step.want)
			}
		}
	}
}
