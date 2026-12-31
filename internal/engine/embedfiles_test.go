package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// A file that comes or goes changes what a pattern names, not the Go files.
func TestSecondEmbeddedFileWithCache(t *testing.T) {
	const said = "a/a.go:6:5 golyze/typecheck invalid go:embed: multiple files for type string"
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/assign: error\n",
		"a/a.go":       "package a\n\nimport _ \"embed\"\n\n//go:embed sql/*.sql\nvar S string\n",
		"a/sql/1.sql":  "",
	})
	second := filepath.Join(dir, "a", "sql", "2.sql")
	for _, want := range [][]string{nil, {said}, nil} {
		if want != nil {
			writeTree(t, dir, map[string]string{"a/sql/2.sql": ""})
		} else if err := os.RemoveAll(second); err != nil {
			t.Fatal(err)
		}
		for _, run := range []string{"after the edit", "without a change"} {
			if fresh, _ := cachetest.Check(t, run, cacheDir, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) }); !slices.Equal(fresh, want) {
				t.Errorf("%s: got %q, want %q", run, fresh, want)
			}
		}
	}
}
