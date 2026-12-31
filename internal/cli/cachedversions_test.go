package cli

import (
	"fmt"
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
// stands for them. The edit names another version in go.mod, or what replaces the module.
func TestCachedVersions(t *testing.T) {
	const (
		dep      = "example.com/dep"
		fork     = "example.com/fork"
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
		name, goMod string
		rule        string // which reports something else in this version
	}{
		{"method deprecated", strings.Replace(goMod, "dep v1.0.0", "dep v1.1.0", 1), "SA1019"},
		{"type with a lock", strings.Replace(goMod, "dep v1.0.0", "dep v1.2.0", 1), "copylocks"},
		{"replaced by a version", goMod + "\nreplace example.com/dep => example.com/dep v1.1.0\n", "SA1019"},
		{"replaced by a fork", goMod + "\nreplace example.com/dep => example.com/fork v1.0.0\n", "copylocks"},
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
				intoModuleCache(t, modcache, fork, "v1.0.0", cachetest.Files{"go.mod": depMod, "dep.go": versions["v1.2.0"]})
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
				edit := cachetest.Edit{Write: cachetest.Files{"m/go.mod": tc.goMod}}
				undo, err := edit.Apply(dir)
				if err != nil {
					t.Fatal(err)
				}
				edited, _ := cachetest.Check(t, "after the edit", cache, run)
				seen := config.name == "many" || config.name == tc.rule
				if same := slices.Equal(edited, base); same == seen {
					t.Errorf("the version leaves what golyze reports as it was: %v, want %v\n%s", same, !seen, strings.Join(edited, "\n"))
				}
				if err := undo(); err != nil {
					t.Fatal(err)
				}
				cachetest.Check(t, "after going back", cache, run)
			})
		}
	}
}

// TestStoredTypes edits a package that imports others from the module cache, whose types
// the run after the first edit keeps, and then has it call functions there that no run has
// looked at. What these do shows only in bodies, which the kept types lack.
func TestStoredTypes(t *testing.T) {
	const (
		goMod = "module example.com/m\n\ngo 1.27\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/low v1.0.0 // indirect\n)\n"
		first = "package m\n\nimport \"example.com/dep\"\n\nfunc F(l dep.Log) { l.Close() }\n"
	)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, cache := t.TempDir(), t.TempDir()
	modcache := filepath.Join(dir, "modcache")
	// Types that take more room than the source are not kept.
	body := "\nfunc padding() {\n" + strings.Repeat("\tprintln(\"a body that no importer needs\")\n", 100) + "}\n"
	intoModuleCache(t, modcache, "example.com/low", "v1.0.0", cachetest.Files{
		"go.mod": "module example.com/low\n\ngo 1.27\n",
		"low.go": "package low\n\nimport \"fmt\"\n\ntype T struct{ N int }\n\nfunc Printf(format string, args ...any) { fmt.Printf(format, args...) }\n" + body,
	})
	intoModuleCache(t, modcache, "example.com/dep", "v1.0.0", cachetest.Files{
		"go.mod": "module example.com/dep\n\ngo 1.27\n\nrequire example.com/low v1.0.0\n",
		"dep.go": "package dep\n\nimport \"example.com/low\"\n\ntype Log struct{ t low.T }\n\n// Deprecated: use another.\nfunc (Log) Close() {}\n\n" +
			"func (Log) Logf(format string, args ...any) { write(format, args...) }\n\nfunc write(format string, args ...any) { low.Printf(format, args...) }\n\n" +
			"func Twice(x int) int { return x * two }\n\nconst two = 2\n" + body,
	})
	if err := (cachetest.Files{
		"m/go.mod": goMod, "m/m.go": first, "m/.golyze.yaml": cachetest.Config(cachetest.Deprecated, "govet/printf: error", "staticcheck/SA4017: error"),
	}).Write(dir); err != nil {
		t.Fatal(err)
	}
	run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, "m"), Args: []string{"./..."}, Limit: time.Minute, Env: []string{
		keptEnv + "=2", "GOMODCACHE=" + modcache, "GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off",
	}}.Run
	run(cache)
	if kept, _ := filepath.Glob(filepath.Join(cache, "types", "*", "*")); len(kept) > 0 {
		t.Errorf("a run on an empty cache kept %d types", len(kept))
	}
	var last []string
	for i, text := range []string{
		first + "\nfunc G() {}\n",
		first + "\nfunc G(l dep.Log) { l.Logf(\"%d\", \"x\") }\n",
		first + "\nfunc G(l dep.Log) {\n\tl.Logf(\"%d\", \"x\")\n\tdep.Twice(1)\n}\n",
	} {
		if err := (cachetest.Files{"m/m.go": text}).Write(dir); err != nil {
			t.Fatal(err)
		}
		last, _ = cachetest.Check(t, fmt.Sprintf("after edit %d", i+1), cache, run)
		if kept, _ := filepath.Glob(filepath.Join(cache, "types", "*", "*")); len(kept) != 2 {
			t.Errorf("after edit %d, the cache has the types of %d packages, want 2", i+1, len(kept))
		}
	}
	for _, rule := range []string{"SA1019", "govet/printf", "staticcheck/SA4017"} {
		if !strings.Contains(strings.Join(last, "\n"), rule) {
			t.Errorf("%s reports nothing:\n%s", rule, strings.Join(last, "\n"))
		}
	}
}

// TestModuleCacheRemoved removes a module that the runs before have the types of, as `go
// clean -modcache` does, and gets it back without a change in the module that is linted.
func TestModuleCacheRemoved(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, cache := t.TempDir(), t.TempDir()
	modcache := filepath.Join(dir, "modcache")
	download := func() {
		t.Helper()
		intoModuleCache(t, modcache, "example.com/dep", "v1.0.0", cachetest.Files{
			"go.mod": "module example.com/dep\n\ngo 1.27\n",
			"p/p.go": "package p\n\nimport \"fmt\"\n\nfunc Logf(format string, args ...any) { fmt.Printf(format, args...) }\n" +
				"\nfunc padding() {\n" + strings.Repeat("\tprintln(\"a body that no importer needs\")\n", 100) + "}\n",
		})
	}
	download()
	const uses = "package m\n\nimport \"example.com/dep/p\"\n\nfunc F() { p.Logf(\"x\") }\n"
	files := cachetest.Files{
		"m/go.mod": "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v1.0.0\n", "m/m.go": uses, "m/.golyze.yaml": cachetest.Config("govet/printf: error"),
	}
	if err := files.Write(dir); err != nil {
		t.Fatal(err)
	}
	run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, "m"), Args: []string{"./..."}, Limit: time.Minute, Env: []string{
		keptEnv + "=2", "GOMODCACHE=" + modcache, "GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off",
	}}.Run
	edit := func(added string) {
		t.Helper()
		if err := (cachetest.Files{"m/m.go": uses + added}).Write(dir); err != nil {
			t.Fatal(err)
		}
	}
	run(cache)
	edit("\nfunc G() {}\n")
	run(cache)
	if err := os.RemoveAll(filepath.Join(modcache, "example.com")); err != nil {
		t.Fatal(err)
	}
	edit("\nfunc G() { p.Logf(\"%d\", \"x\") }\n")
	for _, step := range []struct{ name, want string }{
		{"without the module", "module lookup disabled by GOPROXY=off"},
		{"with the module again", "govet/printf"},
	} {
		if step.want == "govet/printf" {
			download()
		}
		for _, again := range []string{"", ", again"} {
			lines, _ := cachetest.Check(t, step.name+again, cache, run)
			if got := strings.Join(lines, "\n"); !strings.Contains(got, step.want) {
				t.Errorf("%s: want %q in\n%s", step.name, step.want, got)
			}
		}
	}
}
