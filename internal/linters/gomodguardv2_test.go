package linters

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

func TestGomodguardV2Options(t *testing.T) {
	l := Get("gomodguard_v2")
	for _, tt := range []struct {
		option string
		value  any
		err    string
	}{
		{"allowed", []any{map[string]any{"module": "a/b", "version": "one"}}, `module a/b: invalid version constraint "one"`},
		{"blocked", []any{map[string]any{"module": "a/b", "version": "<= y"}}, `module a/b: invalid version constraint "<= y"`},
		{"allowed", []any{map[string]any{"module": "a/b", "match-type": "glob"}}, `unknown match-type "glob"`},
		{"blocked", []any{map[string]any{"module": "a(", "match-type": "regex"}}, "missing closing )"},
		{"allowed", []any{map[string]any{"module": "a/b", "reason": "x"}}, `unknown option "reason"`},
		{"blocked", []any{"a/b"}, "want a map"},
		{"blocked", map[string]any{}, "want a list"},
	} {
		err := configure(t, l, map[string]map[string]any{"blocked-import": {tt.option: tt.value}})
		if err == nil || !strings.Contains(err.Error(), tt.err) {
			t.Errorf("%s %v: error %v, want one with %q", tt.option, tt.value, err, tt.err)
		}
	}
}

// TestBlockReplacementsWithoutModule checks which replacements are pointed
// away from a go.mod that gomodguard would panic on.
func TestBlockReplacementsWithoutModule(t *testing.T) {
	for _, tt := range []struct {
		goMod   string
		blocked bool
	}{
		{"", true},
		{"go 1.24\n\nexclude (\n\tmodule v1.0.0\n)\n", true},
		{"module example.com/a\n", false},
		{"module(\n\texample.com/a\n)\n", false},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(tt.goMod), 0o644); err != nil {
			t.Fatal(err)
		}
		file := &modfile.File{Replace: []*modfile.Replace{{}}}
		file.Replace[0].New.Path = dir
		blockReplacementsWithoutModule(file)
		if got := file.Replace[0].New.Path != dir; got != tt.blocked {
			t.Errorf("%q: blocked %v, want %v", tt.goMod, got, tt.blocked)
		}
	}
}
