package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// TestConfigEdits edits .golyze.yaml and compares runs with the cache to runs on
// an empty one, after the edit and after it is undone. Only packages for which
// the edit changes more than a level are computed.
func TestConfigEdits(t *testing.T) {
	const yaml = `rules:
  staticcheck/ST1003: { level: error, options: { initialisms: [ABC] } }
  modernize/any: warning
  golyze/unused-suppression: error
overrides:
  - files: ["b/**"]
    rules:
      modernize/any: shadow
`
	// The finding in moved is in a file that no package has.
	files := map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":   yaml,
		"base.yaml":      "rules:\n  govet/copylocks: error\n",
		"a/a.go":         abcFile("a", "a") + "\nfunc F(interface{}) {}\n",
		"a/a_test.go":    "package a\n\nfunc G(interface{}) {}\n",
		"b/b.go":         "package b\n\nimport _ \"example.com/m/a\"\n\nfunc F(interface{}) {}\n",
		"used/u.go":      "package used\n\n//golyze:ignore modernize/any an API\nfunc F(interface{}) {}\n\n//golyze:ignore modernize/any not needed\nfunc G() {}\n",
		"moved/moved.go": "package moved\n\n//line elsewhere.go:10\nfunc F(interface{}) {}\n",
	}
	edit := func(old, new string) string {
		if !strings.Contains(yaml, old) {
			t.Fatalf("no %q", old)
		}
		return strings.Replace(yaml, old, new, 1)
	}
	const all = 4 // moved never has an entry while it has a finding
	for _, tc := range []struct {
		name, yaml string
		computed   int
	}{
		{"comment", yaml + "# more\n", 1},
		{"other order", edit("  modernize/any: warning\n  golyze/unused-suppression: error\n", "  golyze/unused-suppression: error\n  modernize/any: warning\n"), 1},
		{"level spelled out", edit("modernize/any: warning", "modernize/any: { level: warning }"), 1},
		{"warning to error", edit("any: warning", "any: error"), 1},
		{"warning to shadow", edit("any: warning", "any: shadow"), 1},
		{"shadow to error", edit("any: shadow", "any: error"), 1},
		{"off", edit("any: warning", "any: off"), 3},
		{"rule added", edit("rules:\n", "rules:\n  govet/copylocks: error\n"), all},
		{"rule added by extends", "extends: [./base.yaml]\n" + yaml, all},
		{"options", edit("[ABC]", "[QQ]"), all},
		{"fix", edit("any: warning", "any: { level: warning, fix: suggestion }"), 3},
		{"unused-suppression off", edit("suppression: error", "suppression: off"), all},
		{"override for no file", yaml + "  - files: [\"none/**\"]\n    rules:\n      staticcheck/ST1003: off\n      govet/copylocks: error\n", 1},
		{"override for one package", yaml + "  - files: [\"b/**\"]\n    rules:\n      govet/copylocks: error\n", 2},
		{"override for tests", yaml + "  - files: [\"**/*_test.go\"]\n    rules:\n      modernize/any: off\n", 2},
		{"override turned off", edit("      modernize/any: shadow", "      modernize/any: off"), 2},
		{"glob of an override", edit("b/**", "used/**"), 1},
		{"override for the file that a directive names", yaml + "  - files: [\"moved/elsewhere.go\"]\n    rules:\n      modernize/any: off\n", 1},
		{"ignored", yaml + "ignores: [\"b/**\"]\n", 2},
		{"ignored file that a directive names", yaml + "ignores: [\"moved/elsewhere.go\"]\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			writeTree(t, dir, files)
			lint := func(cacheDir string) ([]string, string) { return levelsIn(t, dir, cacheDir) }
			first, _ := lint(cache)
			writeTree(t, dir, map[string]string{".golyze.yaml": tc.yaml})
			_, log := cachetest.Check(t, "edited", cache, lint)
			if n := computed(log); n != tc.computed {
				t.Errorf("computed %d packages, want %d\n%s", n, tc.computed, log)
			}
			writeTree(t, dir, map[string]string{".golyze.yaml": yaml})
			if undone, _ := cachetest.Check(t, "undone", cache, lint); !slices.Equal(undone, first) {
				t.Errorf("after the edit is undone: %q, want %q", undone, first)
			}
		})
	}
}

// levelsIn is lintTree with the levels of the findings and whether a fix is safe.
func levelsIn(t *testing.T, dir, cacheDir string) ([]string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &log, Compare: true})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, is := range res.Issues {
		rel, _ := filepath.Rel(dir, is.Pos.Filename)
		fix := is.Fix()
		out = append(out, fmt.Sprintf("%s:%d %s %s safe=%v %s", rel, is.Pos.Line, is.Rule, is.Level, fix != nil && fix.Safe, is.Text))
	}
	for _, err := range res.Errors {
		out = append(out, "error: "+err.Error())
	}
	for _, u := range res.Unshown {
		out = append(out, "unshown: "+u.Text)
	}
	return out, log.String()
}

// TestConfigEditsOfUnshown raises the level of a Go rule whose finding golyze
// cannot show, which fails a run from warning on.
func TestConfigEditsOfUnshown(t *testing.T) {
	rule := &analysis.Analyzer{Name: "nowhere", Doc: "nowhere", Run: func(pass *analysis.Pass) (any, error) {
		pass.Report(analysis.Diagnostic{Message: "somewhere"})
		return nil, nil
	}}
	GoRules, GoRuleModules = []*analysis.Analyzer{rule}, nil
	t.Cleanup(func() { GoRules, GoRuleModules = nil, nil })
	dir, cache := t.TempDir(), t.TempDir()
	yaml := func(level string) map[string]string {
		return map[string]string{".golyze.yaml": "rules:\n  local/nowhere: " + level + "\n"}
	}
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "a.go": "package m\n"})
	for _, step := range []struct{ level, want string }{{"shadow", "unshown: "}, {"error", "error: "}, {"shadow", "unshown: "}} {
		writeTree(t, dir, yaml(step.level))
		got, _ := cachetest.Check(t, step.level, cache, func(cacheDir string) ([]string, string) { return levelsIn(t, dir, cacheDir) })
		if len(got) != 1 || !strings.HasPrefix(got[0], step.want) {
			t.Errorf("%s: %q, want one %q", step.level, got, step.want)
		}
	}
}

// A rule that an override turns on for other files does not run on a package, so
// that a cached result of it lacks no failure of the rule.
func TestOverrideForOtherFilesRunsNothing(t *testing.T) {
	rule := &analysis.Analyzer{Name: "fails", Doc: "fails", Run: func(pass *analysis.Pass) (any, error) {
		return nil, errors.New("failed on " + pass.Pkg.Path())
	}}
	GoRules, GoRuleModules = []*analysis.Analyzer{rule}, nil
	t.Cleanup(func() { GoRules, GoRuleModules = nil, nil })
	dir, cache := t.TempDir(), t.TempDir()
	const yaml = "rules:\n  modernize/any: error\n"
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": yaml, "a/a.go": "package a\n", "b/b.go": "package b\n"})
	lint := func(cacheDir string) ([]string, string) { return levelsIn(t, dir, cacheDir) }
	lint(cache)
	writeTree(t, dir, map[string]string{".golyze.yaml": yaml + "overrides:\n  - files: [\"b/**\"]\n    rules:\n      local/fails: error\n"})
	got, _ := cachetest.Check(t, "override", cache, lint)
	if len(got) != 1 || !strings.Contains(got[0], "example.com/m/b") {
		t.Errorf("got %q, want the failure on b", got)
	}
}
