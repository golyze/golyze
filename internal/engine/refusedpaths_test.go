package engine

import (
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// go names no directory of a package whose import path it does not allow, so nothing of
// it is linted. A run must not pass then.
func TestRefusedImportPaths(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module mod\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
		"m.go": "package mod\n", "a/a.go": "package a\n", "b/b.go": "package b\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ target, want string }{
		{"./...", "go list: mod/a: disallowed import path \"mod/a\"\nmod/b: disallowed import path \"mod/b\""},
		{"./b", "go list: mod/b: disallowed import path \"mod/b\""},
		{"b/b.go", "go list: mod/b: disallowed import path \"mod/b\""},
		{".", ""},
	} {
		_, err := Run(Options{Dir: dir, Patterns: []string{tc.target}, Config: cfg})
		if got := errorText(err); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.target, got, tc.want)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
