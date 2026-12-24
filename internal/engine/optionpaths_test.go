package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestCheckPaths checks which files an option can name.
func TestCheckPaths(t *testing.T) {
	const header, ruleguard = "goheader/header-mismatch: template-path", "gocritic/ruleguard: rules"
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"other/h.txt":           "h",
		"repo/.git/config":      "c",
		"repo/h.txt":            "h",
		"repo/a, b.txt":         "h",
		"repo/rules/a.go":       "package r",
		"repo/m/go.mod":         "module m",
		"repo/m/sub/other.txt":  "h",
		"plain/go.mod":          "module p",
		"plain/h.txt":           "h",
		"plain/sub/other.txt":   "h",
		"loose/sub/other.txt":   "h",
		"loose/h.txt":           "h",
		"repo/linked/ok.go":     "package r",
		"repo/m/sub/deep/x.txt": "h",
	})
	for link, to := range map[string]string{
		"repo/out.txt":     "../other/h.txt",
		"repo/in.txt":      "h.txt",
		"repo/dir":         "../other",
		"repo/linked/b.go": "../../other/h.txt",
		"repo/git":         ".git",
		"way":              "repo/m/sub",
	} {
		if err := os.Symlink(to, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		option, dir, value string
		ok                 bool
	}{
		{header, "repo/m/sub", "other.txt", true},
		{header, "repo/m/sub", "../../h.txt", true},
		{header, "repo/m/sub", "$ROOT/repo/h.txt", true},
		{header, "repo", "a, b.txt", true},
		{header, "repo", "in.txt", true},
		{header, "repo", "missing.txt", true},
		{header, "repo", "missing/h.txt", true},
		{header, "repo", "dir/missing/h.txt", false},
		{header, "way", "../../h.txt", true},
		{header, "way", "../../../other/h.txt", false},
		{header, "way", "other.txt", true},
		{header, "repo/m/sub", "../../../other/h.txt", false},
		{header, "repo", "../missing.txt", false},
		{header, "repo", "$ROOT/other/h.txt", false},
		{header, "repo", "$ROOT/repo/../other/h.txt", false},
		{header, "repo", "out.txt", false},
		{header, "repo", "dir/h.txt", false},
		{header, "repo", "dir/missing.txt", false},
		{header, "repo", ".git/config", false},
		{header, "repo", ".GIT/config", false},
		{header, "repo", "git/config", false},
		{header, "plain/sub", "../h.txt", true},
		{header, "plain/sub", "../../other/h.txt", false},
		{header, "loose/sub", "other.txt", true},
		{header, "loose/sub", "../h.txt", false},
		{ruleguard, "repo/m", "../rules/*.go, ../rules/a.go,", true},
		{ruleguard, "repo", "rules/a.go,../other/h.txt", false},
		{ruleguard, "repo", "linked/*.go", false},
		{ruleguard, "repo", "d*/h.txt", false},
		{ruleguard, "repo", "$ROOT/other/*", false},
	} {
		id, option, _ := strings.Cut(tc.option, ": ")
		chks, err := Checks(&config.Config{Rules: map[string]config.Rule{id: {Level: config.Error}}})
		if err != nil {
			t.Fatal(err)
		}
		value := strings.ReplaceAll(tc.value, "$ROOT", root)
		err = checkPaths(chks[0], map[string]any{option: value}, filepath.Join(root, tc.dir))
		if (err == nil) != tc.ok {
			t.Errorf("%s of %s in %s: %v, want ok %v", option, tc.value, tc.dir, err, tc.ok)
		}
	}
}

// TestCheckPathsTooLong checks a file that can be opened only by its short
// path, through a link, while the path without links is over the limit.
func TestCheckPathsTooLong(t *testing.T) {
	limit := 4096
	if runtime.GOOS == "darwin" {
		limit = 1024
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{"other.txt": "h", "repo/go.mod": "module m"})
	t.Chdir(filepath.Join(root, "repo"))
	deep := strings.Repeat(strings.Repeat("d", 99)+"/", limit/100-1) + strings.Repeat("e", limit%100+80)
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, link := range [][2]string{{deep, "l"}, {filepath.Join(root, "other.txt"), "l/out"}} {
		if err := os.Symlink(link[0], link[1]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.ReadFile("l/out"); err != nil {
		t.Fatal(err)
	}
	chks, err := Checks(&config.Config{Rules: map[string]config.Rule{"goheader/header-mismatch": {Level: config.Error}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPaths(chks[0], map[string]any{"template-path": "l/out"}, filepath.Join(root, "repo")); err == nil {
		t.Error("no error for a file outside")
	}
}
