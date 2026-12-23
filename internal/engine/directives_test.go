package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestLintDirectives checks that staticcheck's `//lint:ignore` directives, while
// honored, reach unused when other files of the package have none.
func TestLintDirectives(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  unused/unused-object: error\n",
		"a.go":        "package m\n\n//lint:ignore U1000 kept for later\nfunc kept() {}\n\nfunc dropped() {}\n",
		"b.go":        "package m\n\n// A comment that is not a directive.\nfunc other() {}\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir(), HonorForeign: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range res.Issues {
		got = append(got, is.Text)
	}
	all := strings.Join(got, "\n")
	if strings.Contains(all, "kept") || !strings.Contains(all, "dropped") || !strings.Contains(all, "other") {
		t.Errorf("issues:\n%s", all)
	}
}
