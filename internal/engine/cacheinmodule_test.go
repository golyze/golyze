package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// runInModule returns a function that lints a module whose cache is in its
// directory cacheDir, and calls do right after the listing.
func runInModule(t *testing.T, cacheDir string) (dir string, run func(do func()) (findings int, log string)) {
	t.Helper()
	dir = t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "a/a.go": "package a\n\nvar A = 1\n"})
	return dir, func(do func()) (int, string) {
		t.Helper()
		log := &onLog{text: "listed ", do: do}
		res, err := Run(Options{Dir: dir, CacheDir: filepath.Join(dir, filepath.FromSlash(cacheDir)), Configs: config.Nearest(Presets), Log: log})
		if err != nil {
			t.Fatal(err)
		}
		return len(res.Issues), log.String()
	}
}

// What golyze stores is no change of the module.
func TestCacheInTheModule(t *testing.T) {
	for _, cacheDir := range []string{"cache", ".cache", "build/cache"} {
		t.Run(cacheDir, func(t *testing.T) {
			dir, run := runInModule(t, cacheDir)
			want := func(what, text string, do func()) {
				t.Helper()
				if _, log := run(do); !strings.Contains(log, text) || strings.Contains(log, "not kept") {
					t.Errorf("%s: want %q, and a result that is kept:\n%s", what, text, log)
				}
			}
			want("first run", "listed ", func() {
				// Whether the run has stored something before it stamps the
				// directories is up to chance.
				for _, entry := range []string{"_cgo/0123456789abcdef0123456789abcdef", "pkg/ab"} {
					if err := os.MkdirAll(filepath.Join(dir, cacheDir, entry), 0o755); err != nil {
						t.Error(err)
					}
				}
			})
			want("no change", "no change since the last run", nil)
			writeTree(t, dir, map[string]string{"a/a.go": "package a\n\nvar A = 12\n"})
			want("edit", "reused the package listing", nil)
			want("no change after the edit", "no change since the last run", nil)
		})
	}
}

// What something else puts beside the entries is one.
func TestPackageAddedInTheCache(t *testing.T) {
	for _, added := range []string{"cache/assigns", "cache/pkg/assigns", "cache/worker/assigns"} {
		for _, during := range []bool{false, true} {
			name := added + " between two runs"
			if during {
				name = added + " during a run"
			}
			t.Run(name, func(t *testing.T) {
				dir, run := runInModule(t, "cache")
				add := func() {
					writeTree(t, dir, map[string]string{added + "/a.go": "package assigns\n\nfunc F(x int) { x = x }\n"})
				}
				if during {
					run(add)
				} else {
					run(nil)
					add()
				}
				for _, what := range []string{"next run", "one more"} {
					if n, log := run(nil); n != 1 {
						t.Errorf("%s: %d findings, want that of the new package:\n%s", what, n, log)
					}
				}
				if err := os.RemoveAll(filepath.Join(dir, added)); err != nil {
					t.Fatal(err)
				}
				if n, log := run(nil); n != 0 {
					t.Errorf("%d findings in a package that is gone:\n%s", n, log)
				}
			})
		}
	}
}
