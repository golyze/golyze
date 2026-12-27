package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// A header outside the package is in no key of golyze, so the stored results of
// a run, of a package and of cgo must each be checked against it.
func TestResultsFollowAHeaderOutsideThePackage(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/printf: error\n",
		"inc/h.h":      "typedef int result;\n",
		"p/p.go":       "package p\n\n/*\n#cgo CFLAGS: -I${SRCDIR}/../inc\n#include \"h.h\"\n*/\nimport \"C\"\nimport \"fmt\"\n\n// F is.\nfunc F() {\n\tvar r C.result\n\tfmt.Printf(\"%d\\n\", r)\n}\n",
		"q/q.go":       "package q\n\nimport \"example.com/m/p\"\n\n// G is.\nfunc G() { p.F() }\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	header := filepath.Join(dir, "inc", "h.h")
	// Results are not kept of a header that changed just before the run.
	age := func(d time.Duration) {
		t.Helper()
		at := time.Now().Add(-d)
		if err := os.Chtimes(header, at, at); err != nil {
			t.Fatal(err)
		}
	}
	age(2 * time.Hour)
	run := func(t *testing.T, cacheDir string) []string {
		t.Helper()
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
		if err != nil || len(res.Errors) > 0 {
			t.Fatal(err, res.Errors)
		}
		var rules []string
		for _, is := range res.Issues {
			rules = append(rules, is.Rule)
		}
		return rules
	}
	check := func(t *testing.T, step string, want ...string) {
		t.Helper()
		for _, c := range []string{cacheDir, ""} {
			if got := run(t, c); !slices.Equal(got, want) {
				t.Errorf("%s, cache %q: %v, want %v", step, c, got, want)
			}
		}
	}
	check(t, "at first")
	check(t, "with no change")
	if err := os.WriteFile(header, []byte("typedef char *result;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	age(time.Hour)
	check(t, "with the header changed", "govet/printf")
	if err := os.Remove(header); err != nil {
		t.Fatal(err)
	}
	// go can still have the output of cgo in its build cache, and golyze takes
	// it then, as go vet does.
	t.Setenv("GOCACHE", t.TempDir())
	check(t, "with the header deleted and go's cache empty", typecheckRule)
}
