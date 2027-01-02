package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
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
		// A plain run must not take this one's result.
		if res, err = Run(Options{Dir: dir, Config: cfg, CacheDir: cache}); err != nil || len(res.Issues) != 3 || res.Files != nil {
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

// A file that the build leaves out is covered by the patterns alone, since go lists no
// package for a directory without any other.
func TestCoversFileOfAWorkspace(t *testing.T) {
	dir := t.TempDir()
	const left = "//go:build never\n\npackage p\n"
	writeTree(t, dir, map[string]string{
		"go.work": "go 1.25\n\nuse (\n\t./a\n\t./b\n)\n", "a/go.mod": "module example.com/a\n\ngo 1.25\n", "a/a.go": "package a\n", "a/sub/s.go": left,
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": left, "other/go.mod": "module example.com/other\n\ngo 1.25\n", "other/o.go": left,
	})
	files := []string{"a/a.go", "a/sub/s.go", "a/gone/g.go", "b/b.go", "other/o.go"}
	for _, tc := range []struct{ in, gowork, pattern, want string }{
		{".", "", "work", "a/a.go a/sub/s.go a/gone/g.go b/b.go"},
		{"b", "", "work", "a/a.go a/sub/s.go a/gone/g.go b/b.go"},
		{"a", "off", "work", "a/a.go a/sub/s.go a/gone/g.go"},
		{".", "", "./a/...", "a/a.go a/sub/s.go a/gone/g.go"},
	} {
		t.Setenv("GOWORK", tc.gowork)
		targets, err := ResolveTargets(Options{Dir: filepath.Join(dir, tc.in), Patterns: []string{tc.pattern}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range files {
			ok, err := targets.CoversFile(filepath.Join(targets.realDir(dir), filepath.FromSlash(f)))
			if err != nil {
				t.Fatal(err)
			}
			if ok {
				got = append(got, f)
			}
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s in %s with GOWORK=%s covers %q, want %q", tc.pattern, tc.in, tc.gowork, got, tc.want)
		}
	}
}

func TestCoversAllOf(t *testing.T) {
	dir := t.TempDir()
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.25\n" }
	writeTree(t, dir, map[string]string{
		"go.work": "go 1.25\n\nuse (\n\t./a\n\t./b\n)\n", "a/go.mod": mod("a"), "a/sub/s.go": "package sub\n",
		"b/go.mod": mod("b"), "other/go.mod": mod("other"),
	})
	for _, tc := range []struct{ in, gowork, patterns, want string }{
		{"a", "", "", "a"},
		{"a/sub", "", "", ""},
		{"a/sub", "", "../...", "a"},
		{"a", "", ".", ""},
		{"a", "", "./sub/...", ""},
		{"a", "", "./s...", ""},
		{"a", "", "./sub/... .", ""},
		{".", "", "a/... ./b/...", "a b"},
		{".", "", dir + "/a...", "a"},
		{".", "", "work", "a b"},
		{"other", "off", "work", "other"},
		{".", "", "example.com/a/...", "a"},
		{"b", "", "example.com/a/sub/...", ""},
		{"b", "", "example.com/a", ""},
		{"b", "", "example.com/...", "a b other"},
	} {
		t.Setenv("GOWORK", tc.gowork)
		targets, err := ResolveTargets(Options{Dir: filepath.Join(dir, tc.in), Patterns: strings.Fields(tc.patterns)})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range []string{"a", "b", "other"} {
			if targets.CoversAllOf(filepath.Join(dir, m)) {
				got = append(got, m)
			}
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%q in %s covers all of %q, want %q", tc.patterns, tc.in, got, tc.want)
		}
	}
}
