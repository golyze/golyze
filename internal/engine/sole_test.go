package engine

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

// TestSole runs one rule where the cache has no results of all, and takes those
// where it has.
func TestSole(t *testing.T) {
	ran := make(chan string, 1000)
	rule := func(name string) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Doc: name, Run: func(pass *analysis.Pass) (any, error) {
			ran <- name
			for _, f := range pass.Files {
				pass.Reportf(f.Name.Pos(), "%s", name)
			}
			return nil, nil
		}}
	}
	GoRules, GoRuleModules = []*analysis.Analyzer{rule("wanted"), rule("other")}, nil
	t.Cleanup(func() { GoRules, GoRuleModules = nil, nil })
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/wanted: shadow\n  local/other: error\n  golyze/unused-suppression: error\n" +
			"overrides:\n  - files: [\"p1/**\"]\n    rules:\n      local/wanted: off\n",
		"p2/i.go": "//golyze:ignore-file local/other a reason\npackage p2\n",
	}
	for i := range 4 {
		files[fmt.Sprintf("p%d/p.go", i)] = fmt.Sprintf("package p%d\n", i)
	}
	writeTree(t, dir, files)
	lint := func(cacheDir string, sole bool) (found string, others int) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		o := Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Compare: true, Sole: sole}
		if sole {
			o.Rules = []string{"local/wanted"}
		}
		res, err := Run(o)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		for _, is := range res.Issues {
			switch is.Rule {
			case "local/wanted":
				fmt.Fprintln(&out, is.Pos, is.Level, is.Text)
			case "local/other":
			default:
				t.Errorf("sole %v: %s: %s", sole, is.Rule, is.Text)
			}
		}
		for len(ran) > 0 {
			if <-ran == "other" {
				others++
			}
		}
		return out.String(), others
	}
	cache := t.TempDir()
	want, _ := lint("", false)
	if strings.Count(want, "\n") != 4 {
		t.Fatalf("all rules find %q", want)
	}
	check := func(step, cacheDir string, others int) {
		t.Helper()
		if got, n := lint(cacheDir, true); got != want || n != others {
			t.Errorf("%s: the other rule ran on %d packages, want %d\n%s\nwant\n%s", step, n, others, got, want)
		}
	}
	check("without a cache", "", 0)
	check("with an empty cache", cache, 0)
	check("again", cache, 0)
	if got, n := lint(cache, false); got != want || n != 4 {
		t.Errorf("after a run of one rule, all find %q, and the other ran on %d packages", got, n)
	}
	writeTree(t, dir, map[string]string{"p0/p.go": "package p0\n\nvar X int\n"})
	check("after an edit and a run of all rules", cache, 1)
}
