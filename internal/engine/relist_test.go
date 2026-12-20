package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wadackel/golyze/internal/config"
)

// TestListingReuse checks that a content-only edit reuses the previous go
// list output, that edits which change the listing do not, and that both
// give the issues of a run without a cache.
func TestListingReuse(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [golyze:recommended]\n",
		"a/a.go":      "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n",
		"b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\nfunc G() { a.F() }\n",
	})
	cache := t.TempDir()
	run := func(cacheDir string) (issues []string, log string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &buf})
		if err != nil {
			t.Fatal(err)
		}
		for _, is := range res.Issues {
			issues = append(issues, fmt.Sprintf("%s %s %s", is.Pos, is.Rule, is.Text))
		}
		slices.Sort(issues)
		return issues, buf.String()
	}
	run(cache)
	for _, tc := range []struct {
		name  string
		files map[string]string
		reuse bool
	}{
		{"body edit", map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\"); os.Chdir(\"y\") }\n"}, true},
		{"new import", map[string]string{"a/a.go": "package a\n\nimport (\n\t\"os\"\n\t\"strings\"\n)\n\nfunc F() { os.Remove(strings.ToLower(\"x\")) }\n"}, false},
		{"import moved between files", map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n", "a/b.go": "package a\n"}, false},
		{"build constraint", map[string]string{"a/b.go": "//go:build ignore\n\npackage a\n"}, false},
		{"package rename", map[string]string{"a/b.go": "package c\n"}, false},
	} {
		writeTree(t, dir, tc.files)
		got, log := run(cache)
		if reused := strings.Contains(log, "reused the package listing"); reused != tc.reuse {
			t.Errorf("%s: reused = %v, want %v\n%s", tc.name, reused, tc.reuse, log)
		}
		want, _ := run("")
		if !slices.Equal(got, want) {
			t.Errorf("%s: issues %q, want %q", tc.name, got, want)
		}
	}
}
