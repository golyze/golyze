package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/pathname"
)

func TestGlobsThroughLinks(t *testing.T) {
	top := pathname.Real(t.TempDir())
	for _, name := range []string{
		"repo/.git/HEAD", "repo/api/a.go", "repo/sub/s.go", "repo/nested/.git/HEAD", "repo/nested/n.go",
		"plain/go.mod", "plain/api/a.go", "bare/api/a.go", "other/.git/HEAD", "other/o.go",
	} {
		write(t, top, name, "")
	}
	for link, to := range map[string]string{
		"link": "repo", "again": "link", "above": ".", "into": "repo/api", "other/into": "../repo/api",
		"repo/alias": "api", "repo/out": "../other", "plain-link": "plain", "bare-link": "bare",
	} {
		if err := os.Symlink(to, filepath.Join(top, link)); err != nil {
			t.Skip(err)
		}
	}
	for _, tc := range []struct{ dir, file, want string }{
		{"repo", "repo/api/a.go", "api/a.go"},
		{"repo", "link/api/a.go", "api/a.go"},
		{"link", "repo/api/a.go", "api/a.go"},
		{"again", "link/api/a.go", "api/a.go"},
		{"link", "above/repo/api/a.go", "api/a.go"},
		{"link", "repo/api/removed/x.go", "api/removed/x.go"},
		{"repo", "link/api/removed/x.go", "api/removed/x.go"},
		{"link/sub", "repo/api/a.go", "../api/a.go"},
		{"link", "repo/nested/n.go", "nested/n.go"},
		{"repo/nested", "link/api/a.go", "../api/a.go"},
		{"other", "link/api/a.go", "../repo/api/a.go"},

		// A link to a directory in the repository, from outside of it and from there.
		{"repo", "into/a.go", "api/a.go"},
		{"repo", "other/into/a.go", "api/a.go"},
		{"into", "repo/api/a.go", "a.go"},
		{"repo", "repo/alias/a.go", "api/a.go"},
		{"repo", "link/alias/a.go", "api/a.go"},
		{"repo/alias", "repo/api/a.go", "a.go"},

		// One that leads out of the directory of the globs has only its name there.
		{"repo", "repo/out/o.go", "out/o.go"},
		{"link", "repo/out/sub/o.go", "out/sub/o.go"},
		{"repo", "link/out/o.go", "out/o.go"},
		{"repo/sub", "link/out/o.go", "../out/o.go"},
		{"repo/out", "repo/api/a.go", "../repo/api/a.go"},

		{"plain-link/api", "plain/api/a.go", "a.go"},
		{"plain-link/api", "plain/m.go", "../m.go"},
		{"bare-link", "bare/api/a.go", "api/a.go"},
		{"other", "repo/api/a.go", "../repo/api/a.go"},
		{"gone", "repo/api/a.go", "../repo/api/a.go"},
	} {
		d := &globDir{path: filepath.Join(top, tc.dir)}
		for range 2 {
			if got := d.rel(filepath.Join(top, tc.file)).path; got != tc.want {
				t.Errorf("%s from %s: %s, want %s", tc.file, tc.dir, got, tc.want)
			}
		}
	}
}

// TestGlobsBySeveralPaths enters repositories by several paths, each with git in other
// places. What a glob matches is the same in all of them.
func TestGlobsBySeveralPaths(t *testing.T) {
	files := []string{"svc/m.go", "svc/gen/g.go", "svc/gen/sub/s.go", "svc/api/a_test.go"}
	globs := []struct {
		glob string
		want []string
	}{
		{"../svc/**", files},
		{"../svc/gen", files[1:3]},
		{"../svc//gen/./*.go", files[1:2]},
		{"../svc/x/../gen/**/", files[1:3]},
		{"../{lib,svc}/*.go", files[:1]},
		{"../**/*_test.go", files[3:]},
		{"../gen/**", nil}, // the directory gen is around the repository
		{"**", nil},
		{"**/*_test.go", nil},
		{"./**/gen/**", nil},
	}
	base := "overrides:\n"
	for i, tc := range globs {
		base += fmt.Sprintf("  - files: [\"%s\"]\n    rules:\n      a/x%d: error\n", tc.glob, i)
	}
	paths := []string{"gen/repo/svc", "repo/svc", "chain/svc", "svc"}
	for _, git := range [][]string{nil, {"."}, {".", "lint"}, {".", "lint", "svc"}, {"lint", "svc"}} {
		top := pathname.Real(t.TempDir())
		write(t, top, "gen/repo/svc/go.mod", "module example.com/m\n")
		for _, dir := range git {
			write(t, top, "gen/repo/"+dir+"/.git/HEAD", "")
		}
		for link, to := range map[string]string{"repo": "gen/repo", "chain": "repo", "svc": "gen/repo/svc", "lint": "gen/repo/lint"} {
			if err := os.Symlink(to, filepath.Join(top, link)); err != nil {
				t.Skip(err)
			}
		}
		write(t, top, "gen/repo/lint/base.yaml", base)
		write(t, top, "gen/repo/svc/.golyze.yaml", "extends: [../lint/base.yaml]\n")
		for _, config := range paths {
			c, err := Load(filepath.Join(top, config, FileName), presets)
			if err != nil {
				t.Fatalf("from %s: %v", config, err)
			}
			for _, at := range paths {
				for _, file := range files {
					for i, tc := range globs {
						r, _ := c.RuleFor(fmt.Sprintf("a/x%d", i), filepath.Join(top, at, strings.TrimPrefix(file, "svc/")))
						if got := r.Level == Error; got != slices.Contains(tc.want, file) {
							t.Errorf("git in %q, the configuration in %s, the file in %s: %q matches %s: %v", git, config, at, tc.glob, file, got)
						}
					}
				}
			}
		}
	}
}

func TestGlobsByAPathOfNoFile(t *testing.T) {
	top := pathname.Real(t.TempDir())
	for _, dir := range []string{"repo/api/sub", "repo/lint/sub", "other"} {
		write(t, top, dir+"/a.go", "")
	}
	for link, to := range map[string]string{"link": "repo", "repo/alias": "api", "repo/ext": "../other", "repo/tools": "lint/sub", "repo/shared": "../other", "repo/api/l.go": "a.go"} {
		if err := os.Symlink(to, filepath.Join(top, link)); err != nil {
			t.Skip(err)
		}
	}
	for _, tc := range []struct{ dir, glob, want string }{
		// The directory of the globs is a link itself.
		{"repo/tools", "../api/**", "../api is ../../api without symbolic links and \"..\", so write \"../../api/**\""},
		{"repo/tools", "../../api/**", ""},
		{"repo/shared", "../api/**", "so write \"../repo/api/**\""},
		// A link out of the repository keeps its name, also from beside it.
		{"repo/lint", "../ext/**", ""},
		{"repo", "alias/**", "line 1: the glob \"alias/**\" matches no file: alias is api without symbolic links and \"..\", so write \"api/**\""},
		{"repo", "alias", "so write \"api\""},
		{"repo", "./alias/sub/*.go", "so write \"api/sub/*.go\""},
		{"repo", "{lint,alias}/**", "so write \"api/**\""},
		{"repo/lint", "../alias/**", "so write \"../api/**\""},
		{"repo/lint", "../../link/api/**", "so write \"../api/**\""},
		{"repo/lint", "../lint/**", "so write \"**\""},
		{"repo", "api/**", ""},
		{"repo", "ext/**", ""},
		{"repo", "api/l.go", ""},
		{"repo", "nothing/**", ""},
		{"repo/lint", "../**", ""},
		{"link", "api/**", ""},
	} {
		_, err := Parse(filepath.Join(top, tc.dir, "x.yaml"), []byte("ignores: [\""+tc.glob+"\"]"), presets)
		if got := fmt.Sprint(err); tc.want == "" && err != nil || !strings.Contains(got, tc.want) {
			t.Errorf("%s in %s: %s, want %q", tc.glob, tc.dir, got, tc.want)
		}
	}
	if _, err := Parse(filepath.Join(top, "repo/x.yaml"), []byte("ignores: [\"**\", \"!alias/**\"]"), presets); err == nil || !strings.Contains(err.Error(), "so write \"!api/**\"") {
		t.Error(err)
	}
}

// By the text alone, .. at a link leads to another file or to none.
func TestExtendsAboveALink(t *testing.T) {
	top := pathname.Real(t.TempDir())
	write(t, top, "repo/.golyze.yaml", "rules:\n  a/x: error\n")
	write(t, top, "repo/svc/.golyze.yaml", "extends: [../.golyze.yaml]\n")
	write(t, top, "else/.golyze.yaml", "rules: {}\n")
	if err := os.Symlink("../repo/svc", filepath.Join(top, "else/link")); err != nil {
		t.Skip(err)
	}
	t.Chdir(filepath.Join(top, "else/link"))
	for _, path := range []string{FileName, "../.golyze.yaml", filepath.Join(top, "else/link/.golyze.yaml"), filepath.Join(top, "else/link") + "/../.golyze.yaml"} {
		c, err := Load(path, presets)
		if err != nil {
			t.Errorf("%s: %v", path, err)
		} else if c.Rules["a/x"].Level != Error {
			t.Errorf("%s read %v", path, c.Files)
		}
	}
}

// The rules of a directory that two files reach by different paths are there once.
func TestRulesBesideFilesOfTwoPaths(t *testing.T) {
	top := pathname.Real(t.TempDir())
	write(t, top, "tools/lint/.golyze/rules/go.mod", "module example.com/rules\n")
	write(t, top, "tools/lint/a.yaml", "rules: {}\n")
	beside := write(t, top, "tools/lint/b.yaml", "extends: [../../lint/a.yaml]\n")
	both := write(t, top, FileName, "extends: [./lint/a.yaml, ./tools/lint/b.yaml]\n")
	if err := os.Symlink("tools/lint", filepath.Join(top, "lint")); err != nil {
		t.Skip(err)
	}
	for path, want := range map[string]string{beside: "tools/lint", both: "lint"} {
		c, err := Load(path, presets)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{filepath.Join(top, want, ".golyze", "rules")}; !slices.Equal(c.RuleDirs, want) {
			t.Errorf("%s: rules in %q, want %q", path, c.RuleDirs, want)
		}
	}
}

func TestViews(t *testing.T) {
	top := pathname.Real(t.TempDir())
	base := write(t, top, "repo/shared/base.yaml", "ignores: [\"../gen/**\"]\n")
	write(t, top, "repo/.git/HEAD", "")
	own := write(t, top, "repo/.golyze.yaml", "overrides:\n  - files: [\"api/**\"]\n    rules:\n      a/x: error\n")
	both := write(t, top, "repo/both.yaml", "extends: [./shared/base.yaml]\noverrides:\n  - files: [\"api/**\"]\n    rules:\n      a/x: error\n")
	link := filepath.Join(top, "link")
	if err := os.Symlink("repo", link); err != nil {
		t.Skip(err)
	}
	api, linked := filepath.Join(top, "repo/api"), filepath.Join(link, "api")
	views := func(path, dir string) []View {
		t.Helper()
		c, err := Load(path, presets)
		if err != nil {
			t.Fatal(err)
		}
		return c.Views(dir, "")
	}
	if got := views(own, api); len(got) != 0 {
		t.Errorf("%v for files below the only directory of globs", got)
	}
	if got, want := views(both, api), (View{filepath.Dir(base), api, "../api", false, true}); len(got) != 1 || got[0] != want {
		t.Errorf("%v, want only %v", got, want)
	}
	got, want := views(own, linked), View{filepath.Dir(own), linked, "api", true, false}
	if len(got) != 1 || got[0] != want || !got[0].Holds() {
		t.Fatalf("%v, want only %v", got, want)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(top, link); err != nil {
		t.Fatal(err)
	}
	if got[0].Holds() {
		t.Error("the view holds after the link leads elsewhere")
	}
}

func TestGlobsOutsideTheDirectory(t *testing.T) {
	top := pathname.Real(t.TempDir())
	write(t, top, "go.mod", "module example.com/g\n")
	write(t, top, "lint/a.go", "")
	file := func(path string) string { return filepath.Join(top, filepath.FromSlash(path)) }
	for _, tc := range []struct {
		from, glob, file string
		want             bool
	}{
		{"lint", "**", "pkg/a.go", false},
		{"lint", "**/*.go", "pkg/a.go", false},
		{"lint", "**/gen/**", "pkg/gen/g.go", false},
		{"lint", "*/*/*.go", "pkg/gen/g.go", false},
		{"lint", "**/*.go", "lint/sub/a.go", true},
		{"lint", "../pkg", "pkg/a.go", true},
		{"lint", "./../pkg", "pkg/a.go", true},
		{"lint", "..", "pkg/a.go", true},
		{"lint/deeper", "**", "lint/a.go", false},
		{".", "**/*.go", "pkg/a.go", true},
		{".", "**/*.go", "../other/a.go", true},
	} {
		globs, err := CompileGlobs([]string{tc.glob})
		if err != nil {
			t.Fatal(err)
		}
		c := &Config{Ignores: globs, ignoresDir: &globDir{path: filepath.Join(top, tc.from), given: true}}
		if got := c.Ignored(file(tc.file)); got != tc.want {
			t.Errorf("%q in %s ignores %s: %v, want %v", tc.glob, tc.from, tc.file, got, tc.want)
		}
	}

	// A submodule is still a subdirectory of the repository of the linted files.
	write(t, top, ".git/HEAD", "")
	write(t, top, "sub/.git", "")
	for file, want := range map[string]map[string]bool{
		"pkg/a.go": {"**/*.go": false, "../**/*.go": true, "../pkg": true}, "sub/a.go": {"**/*.go": true}, "../other/a.go": {"**/*.go": true},
	} {
		for glob, want := range want {
			globs, err := CompileGlobs([]string{glob})
			if err != nil {
				t.Fatal(err)
			}
			c := &Config{Ignores: globs, ignoresDir: &globDir{path: filepath.Join(top, "sub"), given: true}}
			if got := c.Ignored(filepath.Join(top, filepath.FromSlash(file))); got != want {
				t.Errorf("%q in a submodule ignores %s: %v, want %v", glob, file, got, want)
			}
		}
	}

	globs, err := CompileGlobs([]string{TestFiles})
	if err != nil {
		t.Fatal(err)
	}
	below := &Config{Ignores: globs, ignoresDir: &globDir{path: file("lint"), given: true}}
	root := &Config{Ignores: globs, ignoresDir: &globDir{path: top, given: true}}
	for _, tc := range []struct {
		name string
		got  bool
		want bool
	}{
		{"below, everywhere", below.IgnoresTests(top), false},
		{"below, in its directory", below.IgnoresTestsIn(file("lint/sub")), true},
		{"below, outside", below.IgnoresTestsIn(file("pkg")), false},
		{"submodule, everywhere", (&Config{Ignores: globs, ignoresDir: &globDir{path: file("sub"), given: true}}).IgnoresTests(top), false},
		{"submodule, in it", (&Config{Ignores: globs, ignoresDir: &globDir{path: file("sub"), given: true}}).IgnoresTests(file("sub")), true},
		{"root, everywhere", root.IgnoresTests(top), true},
		{"root, in a directory", root.IgnoresTestsIn(file("pkg")), true},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}
