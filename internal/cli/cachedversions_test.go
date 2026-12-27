package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/golyze/golyze/internal/cachetest"
)

// intoModuleCache writes a version of a module as go keeps it once downloaded.
func intoModuleCache(t *testing.T, modcache, path, version string, files cachetest.Files) {
	t.Helper()
	at := path + "@" + version
	dir := filepath.Join(modcache, filepath.FromSlash(at))
	if err := files.Write(dir); err != nil {
		t.Fatal(err)
	}
	// go takes a module without this for one that it has yet to fetch.
	sum, err := dirhash.HashDir(dir, at, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	download := "cache/download/" + path + "/@v/" + version
	if err := (cachetest.Files{
		download + ".mod":     files["go.mod"],
		download + ".info":    `{"Version":"` + version + `"}`,
		download + ".ziphash": sum,
	}).Write(modcache); err != nil {
		t.Fatal(err)
	}
}

// TestCachedVersions is TestCachedEdits for modules in the module cache, whose
// files golyze does not read to find out whether they changed: the version
// stands for them. The edit names another version in go.mod.
func TestCachedVersions(t *testing.T) {
	const (
		dep      = "example.com/dep"
		shows    = "example.com/shows"
		plain    = "package dep\n\ntype T struct{}\n\nfunc (T) Close() {}\n"
		depMod   = "module example.com/dep\n\ngo 1.27\n"
		showsMod = "module example.com/shows\n\ngo 1.27\n\nrequire example.com/dep v1.0.0\n"
		goMod    = "module example.com/m\n\ngo 1.27\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/shows v1.0.0\n)\n"
		direct   = "package p\n\nimport \"example.com/dep\"\n\nfunc F() { var t dep.T; t.Close() }\n\nfunc G(t dep.T) {}\n"
		// q sees T only through another module, whose version stays.
		indirect = "package q\n\nimport \"example.com/shows\"\n\nfunc F() { shows.T.Close() }\n\nfunc G() { t := shows.T; t.Close() }\n"
	)
	// Only the version tells these apart in a key: each has the same file names
	// and imports. The lock is one of its own for that reason.
	versions := map[string]string{
		"v1.0.0": plain,
		"v1.1.0": strings.Replace(plain, "func (T) Close", "// Deprecated: use another.\nfunc (T) Close", 1),
		"v1.2.0": strings.Replace(plain, "type T struct{}", "type T struct{ l lock }\n\ntype lock struct{}\n\nfunc (*lock) Lock()   {}\nfunc (*lock) Unlock() {}", 1),
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, version string
		rule          string // which reports something else in this version
	}{
		{"method deprecated", "v1.1.0", "SA1019"},
		{"type with a lock", "v1.2.0", "copylocks"},
	} {
		for _, config := range []struct{ name, text string }{
			{"SA1019", cachetest.Config(cachetest.Deprecated)},
			{"copylocks", cachetest.Config("govet/copylocks: error")},
			{"many", cachetest.ManyConfig()},
		} {
			t.Run(tc.name+"/"+config.name, func(t *testing.T) {
				t.Parallel()
				dir, cache := t.TempDir(), t.TempDir()
				modcache := filepath.Join(dir, "modcache")
				for version, text := range versions {
					intoModuleCache(t, modcache, dep, version, cachetest.Files{"go.mod": depMod, "dep.go": text})
				}
				intoModuleCache(t, modcache, shows, "v1.0.0", cachetest.Files{
					"go.mod":   showsMod,
					"shows.go": "package shows\n\nimport \"example.com/dep\"\n\nvar T dep.T\n",
				})
				if err := (cachetest.Files{
					"m/go.mod": goMod, "m/.golyze.yaml": config.text, "m/p/p.go": direct, "m/q/q.go": indirect,
				}).Write(dir); err != nil {
					t.Fatal(err)
				}
				run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, "m"), Args: []string{"./..."}, Limit: time.Minute, Env: []string{
					keptEnv + "=2", "GOMODCACHE=" + modcache, "GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off",
				}}.Run
				base, _ := run(cache)
				edit := cachetest.Edit{Write: cachetest.Files{"m/go.mod": strings.Replace(goMod, "dep v1.0.0", "dep "+tc.version, 1)}}
				undo, err := edit.Apply(dir)
				if err != nil {
					t.Fatal(err)
				}
				edited, _ := cachetest.Check(t, "with "+tc.version, cache, run)
				seen := config.name == "many" || config.name == tc.rule
				if same := slices.Equal(edited, base); same == seen {
					t.Errorf("the version leaves what golyze reports as it was: %v, want %v\n%s", same, !seen, strings.Join(edited, "\n"))
				}
				if err := undo(); err != nil {
					t.Fatal(err)
				}
				cachetest.Check(t, "with v1.0.0 again", cache, run)
			})
		}
	}
}
