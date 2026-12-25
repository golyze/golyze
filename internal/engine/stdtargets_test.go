package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestStandardTargetsWithShippedFacts checks that a package of the standard
// library is linted when it is a target, although golyze ships its facts, and
// that its findings do not depend on them.
func TestStandardTargetsWithShippedFacts(t *testing.T) {
	useGoRules(t, ssaRule("ssa"))
	// golyze reads the shipped facts when a rule needs them, as SA1019 does.
	const everyFunc = "rules:\n  staticcheck/SA1019: error\n  gocyclo/high-complexity: { level: error, options: { min-complexity: 1 } }\n"
	for _, tc := range []struct{ name, config string }{
		{"known facts", everyFunc},
		{"a Go rule with facts", everyFunc + "  local/ssa: error\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": tc.config})
			cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			lint := func(cacheDir, target string) []string {
				t.Helper()
				res, err := Run(Options{Dir: dir, Patterns: []string{target}, Config: cfg, CacheDir: cacheDir})
				if err != nil {
					t.Fatal(err)
				}
				for _, err := range res.Errors {
					t.Error(err)
				}
				var out []string
				for _, is := range res.Issues {
					out = append(out, fmt.Sprintf("%s:%d:%d %s %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
				}
				slices.Sort(out)
				return out
			}
			// The first has no tests. The tests of the second are all in a
			// package of their own, and the third has some in its own package.
			for _, target := range []struct{ path, file string }{
				{"internal/coverage/calloc", "batchcounteralloc.go"}, {"errors", "join.go"}, {"io", "multi.go"},
			} {
				t.Setenv("GOLYZE_STDFACTS", "off")
				want := lint(t.TempDir(), target.path)
				inFile := func(s string) bool { return strings.HasPrefix(s, target.file+":") }
				if !slices.ContainsFunc(want, inFile) {
					t.Fatalf("%s without shipped facts: no finding in %s: %q", target.path, target.file, want)
				}
				t.Setenv("GOLYZE_STDFACTS", "on")
				cacheDir := t.TempDir()
				for _, run := range []string{"first", "cached"} {
					if got := lint(cacheDir, target.path); !slices.Equal(got, want) {
						t.Errorf("%s, %s run with shipped facts: %q\nwithout: %q", target.path, run, got, want)
					}
				}
			}
		})
	}
}
