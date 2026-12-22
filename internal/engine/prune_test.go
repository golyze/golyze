package engine

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestPrunedDependencies checks that a package that dependencies import
// only for their function bodies is skipped, on the first run and on a run
// after a root's edit, that the issues stay those of a run without a cache,
// and that a dependency's edit that starts to refer to it in a declaration
// brings it back.
func TestPrunedDependencies(t *testing.T) {
	root := t.TempDir()
	dep := `package d

import (
	"example.com/dep/body"
	"example.com/dep/sig"
)

// Deprecated: use G.
func Old() sig.T { body.Do(); return 0 }
`
	writeTree(t, root, map[string]string{
		"dep/go.mod":       "module example.com/dep\n\ngo 1.27\n",
		"dep/d/d.go":       dep,
		"dep/sig/sig.go":   "package sig\n\ntype T int\n",
		"dep/body/body.go": "package body\n\nfunc Do() {}\n",
		"m/go.mod":         "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/golyze.yaml":    "rules:\n  staticcheck/SA1019: error\n",
		"m/r/r.go":         "package r\n\nimport \"example.com/dep/d\"\n\nfunc F() { d.Old() }\n",
	})
	dir := filepath.Join(root, "m")
	cacheDir := t.TempDir()
	wave := regexp.MustCompile(`computed (\d+) packages \(\d+ linted, (\d+) skipped\)`)
	run := func(cacheDir string) (issues []string, computed, skipped int, log string) {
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
		for _, m := range wave.FindAllStringSubmatch(buf.String(), -1) {
			var c, s int
			if _, err := fmt.Sscan(m[1]+" "+m[2], &c, &s); err != nil {
				t.Fatal(err)
			}
			computed += c
			skipped += s
		}
		return issues, computed, skipped, buf.String()
	}
	check := func(name string, wantSkipped int, wantComputed int) {
		t.Helper()
		got, computed, skipped, log := run(cacheDir)
		want, _, _, _ := run("")
		if len(want) == 0 {
			t.Fatalf("%s: no issues to compare", name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: issues %q, want %q\n%s", name, got, want, log)
		}
		if skipped != wantSkipped || wantComputed >= 0 && computed != wantComputed {
			t.Errorf("%s: computed %d and skipped %d packages, want %d and %d\n%s", name, computed, skipped, wantComputed, wantSkipped, log)
		}
	}
	check("first run", 1, -1)
	writeTree(t, dir, map[string]string{"r/r.go": "package r\n\nimport \"example.com/dep/d\"\n\n// F calls Old.\nfunc F() { d.Old() }\n"})
	check("root edited", 0, 1)
	writeTree(t, root, map[string]string{"dep/d/d.go": dep + "\nvar V = body.Do\n"})
	check("dependency refers to it", 0, -1)
}
