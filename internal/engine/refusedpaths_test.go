package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// go names no directory of a package whose import path it does not allow, or that the
// standard library has too, so nothing of it is linted. A run must not pass then.
func TestRefusedImportPaths(t *testing.T) {
	for _, tc := range []struct {
		module, target string
		want           string // what the error starts with, or "" for none
	}{
		{"mod", "./...", "go list: mod/a: disallowed import path \"mod/a\"\nmod/b: disallowed import path \"mod/b\""},
		{"mod", "./b", "go list: mod/b: disallowed import path \"mod/b\""},
		{"mod", "b/b.go", "go list: mod/b: disallowed import path \"mod/b\""},
		{"mod", ".", ""},
		{"sort", "./...", "go list: sort: ambiguous import: found package sort in multiple modules"},
		{"sort", "m.go", "go list: sort: ambiguous import: found package sort in multiple modules"},
		{"sort", "./a", ""},
	} {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{
			"go.mod": "module " + tc.module + "\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
			"m.go": "package m\n", "a/a.go": "package a\n", "b/b.go": "package b\n",
		})
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Run(Options{Dir: dir, Patterns: []string{tc.target}, Config: cfg})
		if got := errorText(err); tc.want == "" && got != "" || !strings.HasPrefix(got, tc.want) {
			t.Errorf("module %s, %s: got %q, want %q", tc.module, tc.target, got, tc.want)
		}
	}
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
