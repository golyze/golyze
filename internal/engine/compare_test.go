package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

func TestCompare(t *testing.T) {
	useIdentRules(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.25\n\nrequire example.com/x v0.0.0\n\nreplace example.com/x => ./x\n",
		".golyze.yaml": identRules,
		"a.go":         "package m\n\nimport _ \"example.com/x\"\n\nvar bad1, worse1, bad2 int\n",
		// The package and its test variant both report on a.go.
		"a_test.go": "package m\n",
		"x/go.mod":  "module example.com/x\n\ngo 1.25\n",
		"x/x.go":    "package x\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	for _, run := range []string{"cold", "unchanged"} {
		res, err := Run(Options{Dir: dir, Config: cfg, CacheDir: cache, Compare: true})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, fmt.Sprintf("%d %s", is.Pos.Column, is.Rule))
		}
		if want := []string{"5 local/bad", "11 local/worse", "19 local/bad"}; !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", run, got, want)
		}
		for _, name := range []string{"a.go", "a_test.go", "go.mod", ".golyze.yaml", "x/go.mod", "x/x.go"} {
			if !slices.Contains(res.Files, filepath.Join(dir, name)) {
				t.Errorf("%s: %s is not among the files %q", run, name, res.Files)
			}
		}
		// A run that reports one finding per line must not take this one's.
		if res, err = Run(Options{Dir: dir, Config: cfg, CacheDir: cache}); err != nil || len(res.Issues) != 1 || res.Files != nil {
			t.Errorf("%s: a plain run reports %v, %v", run, res, err)
		}
	}
}

func TestUnmatchedPatternsAreNamed(t *testing.T) {
	useIdentRules(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.25\n", ".golyze.yaml": identRules, "a.go": "package m\n", "sub/s.go": "package sub\n"})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(Options{Dir: dir, Patterns: []string{"./...", "./no", "./no/...", "./sub"}, Config: cfg})
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("error %v, want a usage error", err)
	}
	slices.Sort(ue.Patterns)
	if want := []string{"./no", "./no/..."}; !slices.Equal(ue.Patterns, want) {
		t.Errorf("unmatched %q, want %q", ue.Patterns, want)
	}
}
