package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// TestIndirectFactsMatchUncached changes the facts of a package the callers
// do not import, and nothing else an importer can see: they reach its type
// through another package's API. The run through the cache must report as
// one on an empty cache, and leave alone the importers that do not reach the
// type.
func TestIndirectFactsMatchUncached(t *testing.T) {
	const (
		plain      = "package e\n\ntype X struct{}\n\nfunc (X) Old() {}\n\ntype K int\n\nconst (\n\tA K = iota\n\tB\n)\n"
		deprecated = "package e\n\ntype X struct{}\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc (X) Old() {}\n\ntype K int\n\nconst (\n\tA K = iota\n\tB\n)\n"
	)
	base := map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  exhaustive/non-exhaustive: error\n",
		"e/e.go":      plain,
		// x is between: d names e.X only through what x gives it.
		"x/x.go":         "package x\n\nimport \"example.com/m/e\"\n\ntype T struct{ F e.X }\n\nfunc New() T { return T{} }\n",
		"d/d.go":         "package d\n\nimport \"example.com/m/x\"\n\nvar V = x.New().F\n\ntype W struct{ T x.T }\n\ntype Other struct{}\n\nfunc (Other) M() {}\n",
		"direct/p.go":    "package direct\n\nimport \"example.com/m/x\"\n\nfunc F() { x.New().F.Old() }\n",
		"variable/p.go":  "package variable\n\nimport \"example.com/m/d\"\n\nfunc F() { d.V.Old() }\n",
		"field/p.go":     "package field\n\nimport \"example.com/m/d\"\n\nfunc F(w d.W) { w.T.F.Old() }\n",
		"unrelated/p.go": "package unrelated\n\nimport \"example.com/m/d\"\n\nfunc F(o d.Other) { o.M() }\n",
	}
	run := func(t *testing.T, dir, cacheDir string) ([]string, string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var log strings.Builder
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &log})
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, is := range res.Issues {
			lines = append(lines, filepath.Base(filepath.Dir(is.Pos.Filename))+": "+is.Text)
		}
		slices.Sort(lines)
		return lines, log.String()
	}
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, base)
	if got, _ := run(t, dir, cacheDir); len(got) > 0 {
		t.Fatalf("issues before the edit: %q", got)
	}
	for _, step := range []struct {
		name, src string
		issues    int
		// All seven but unrelated, which refers to nothing of e's, and once
		// e has an entry from before the edit, e.
		computed int
	}{{"deprecated", deprecated, 3, 6}, {"undone", plain, 0, 5}, {"deprecated again", deprecated, 3, 5}} {
		writeTree(t, dir, map[string]string{"e/e.go": step.src})
		want, log := cachetest.Check(t, step.name, cacheDir, func(cacheDir string) ([]string, string) { return run(t, dir, cacheDir) })
		if n := computed(log); n != step.computed {
			t.Errorf("%s: computed %d packages, want %d\n%s", step.name, n, step.computed, log)
		}
		if n := strings.Count(strings.Join(want, "\n"), "deprecated"); n != step.issues {
			t.Errorf("%s: %d issues on an empty cache, want %d: %q", step.name, n, step.issues, want)
		}
	}
}
