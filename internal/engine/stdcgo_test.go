package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestStandardTargetsWithCgo checks that rules run on packages of the Go
// installation that use cgo. With `import "C"` faked, they crash on
// expressions without a type.
func TestStandardTargetsWithCgo(t *testing.T) {
	src := goSource(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "m.go": "package m\n"})
	for _, tc := range []struct {
		name     string
		patterns []string
		shipped  []string // values of GOLYZE_STDFACTS
	}{
		{"one package", []string{"cmd/cgo/internal/test/issue8756"}, []string{"on", "off"}},
		// All packages of cmd that use cgo.
		{"several packages", []string{"cmd/cgo/internal/..."}, []string{"on"}},
		// On Linux, net and os/user use cgo, and golyze has the types of what
		// lies between them and net/http. On macOS, the tests of net have
		// types of net/internal/cgotest.
		{"targets that import targets", []string{"net", "net/http", "net/internal/cgotest", "os/user", "plugin", "runtime/cgo"}, []string{"on", "off"}},
	} {
		for _, shipped := range tc.shipped {
			t.Run(tc.name+", shipped data "+shipped, func(t *testing.T) {
				t.Setenv("GOLYZE_STDFACTS", shipped)
				cfg, err := config.Default(dir, Presets)
				if err != nil {
					t.Fatal(err)
				}
				var patterns []string
				for _, p := range tc.patterns { // by path, since golyze refuses the import paths
					patterns = append(patterns, filepath.Join(src, p))
				}
				res, err := Run(Options{Dir: dir, Patterns: patterns, Config: cfg, CacheDir: t.TempDir()})
				if err != nil {
					t.Fatal(err)
				}
				for _, err := range res.Errors {
					line, _, _ := strings.Cut(err.Error(), "\n")
					t.Error(line)
				}
				for _, is := range res.Issues {
					if is.Rule == typecheckRule {
						t.Errorf("%s: %s", is.Pos, is.Text)
					}
				}
			})
		}
	}
}
