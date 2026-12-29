package engine

import (
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// A module that a directory replaces has a version, as one in the module cache has, and
// so has a vendored one. Their files can change all the same.
func TestModuleWithAVersionThatIsEditedDuringTheRun(t *testing.T) {
	const goMod = "module example.com/m\n\ngo 1.26\n\nrequire example.com/lib v0.1.0\n"
	const libMod, before, after = "module example.com/lib\n\ngo 1.26\n", "package lib\n\nfunc G() {}\n", "package lib\n"
	for name, tc := range map[string]struct {
		lib   string
		files map[string]string
	}{
		"replaced": {"lib", map[string]string{"m/go.mod": goMod + "\nreplace example.com/lib => ../lib\n", "lib/go.mod": libMod}},
		"vendored": {"m/vendor/example.com/lib", map[string]string{
			"m/go.mod": goMod, "m/vendor/modules.txt": "# example.com/lib v0.1.0\n## explicit; go 1.26\nexample.com/lib\n",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			root, cacheDir := t.TempDir(), t.TempDir()
			lib := filepath.Join(tc.lib, "lib.go")
			files := map[string]string{"m/a.go": "package m\n\nimport \"example.com/lib\"\n\nvar _ = lib.G\n", lib: before}
			maps.Copy(files, tc.files)
			writeTree(t, root, files)
			lint := func(cacheDir string, log *onLog) int {
				o := Options{Dir: filepath.Join(root, "m"), CacheDir: cacheDir, Configs: config.Nearest(Presets)}
				if log != nil {
					o.Log = log
				}
				res, err := Run(o)
				if err != nil {
					t.Fatal(err)
				}
				return len(res.Issues)
			}
			edited := false
			lint(cacheDir, &onLog{text: "listed ", do: func() {
				edited = true
				if err := os.WriteFile(filepath.Join(root, lib), []byte(after), 0o644); err != nil {
					t.Error(err)
				}
			}})
			got, want := lint(cacheDir, nil), lint("", nil)
			if !edited || want == 0 || got != want {
				t.Errorf("edited %v; after it %d findings, without the cache %d", edited, got, want)
			}
		})
	}
}
