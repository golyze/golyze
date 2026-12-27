package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGlobsThroughLinks(t *testing.T) {
	top := RealDir(t.TempDir())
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
		{"link/sub", "repo/api/a.go", "../api/a.go"},
		{"link", "repo/nested/n.go", "nested/n.go"},

		// A link to a directory in the repository, from outside of it.
		{"repo", "into/a.go", "api/a.go"},
		{"repo", "other/into/a.go", "api/a.go"},
		{"into", "repo/api/a.go", "a.go"},

		// A link in the repository has its own name.
		{"repo", "repo/alias/a.go", "alias/a.go"},
		{"repo", "link/alias/a.go", "alias/a.go"},
		{"link", "repo/alias/a.go", "alias/a.go"},
		{"repo/alias", "repo/api/a.go", "../api/a.go"},
		{"link/alias", "repo/api/a.go", "../api/a.go"},
		{"repo/out", "repo/api/a.go", "../api/a.go"},

		// Without git, the module is the repository, and else the directory.
		{"plain-link/api", "plain/api/a.go", "a.go"},
		{"plain-link/api", "plain/m.go", "../m.go"},
		{"bare-link", "bare/api/a.go", "api/a.go"},

		{"other", "repo/api/a.go", "../repo/api/a.go"},
		{"other", "link/api/a.go", "../link/api/a.go"},
		{"repo/nested", "link/api/a.go", "../../link/api/a.go"},
		{"gone", "repo/api/a.go", "../repo/api/a.go"},
	} {
		d := newGlobDir(filepath.Join(top, tc.dir))
		for range 2 {
			spelled, err := filepath.Rel(filepath.Join(top, tc.dir), filepath.Join(top, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			want := relPaths{spelled: spelled}
			if tc.want != spelled {
				want.inRepository = tc.want
			}
			got := d.rel(filepath.Join(top, tc.file))
			got.outside = false // TestGlobsOutsideTheDirectory is about it
			if got != want {
				t.Errorf("%s from %s: %+v, want %+v", tc.file, tc.dir, got, want)
			}
		}
	}
}

func TestGlobListWithTwoPaths(t *testing.T) {
	file := relPaths{spelled: "../link/api/gen/g.go", inRepository: "api/gen/g.go"}
	for _, tc := range []struct {
		globs []string
		want  bool
	}{
		{[]string{"api/**"}, true},
		{[]string{"../link/api/**"}, true},
		{[]string{"../real/api/**"}, false},
		{[]string{"../link/api/**", "!api/gen/**"}, false},
		{[]string{"api/**", "!../link/api/gen/**"}, false},
		{[]string{"../link/api/**", "!api/gen/**", "api/gen/g.go"}, true},
		{[]string{"!api/gen/**", "../link/api/**"}, true},
		{[]string{"!api/**"}, false},
		{[]string{"../**"}, true},
		{[]string{"**/link/**"}, false},
		{[]string{"**/*.go", "!**/link/**"}, true},
		{[]string{"**/*.go", "!../link/**"}, false},
	} {
		globs, err := CompileGlobs(tc.globs)
		if err != nil {
			t.Fatal(err)
		}
		if got := matchAny(globs, file); got != tc.want {
			t.Errorf("%q: %v, want %v", tc.globs, got, tc.want)
		}
	}
}

func TestViews(t *testing.T) {
	top := RealDir(t.TempDir())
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
	if got, want := views(both, api), (View{filepath.Dir(base), api, "../api", true}); len(got) != 1 || got[0] != want {
		t.Errorf("%v, want only %v", got, want)
	}
	got, want := views(own, linked), View{filepath.Dir(own), linked, "api", false}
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
	top := RealDir(t.TempDir())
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
		c := &Config{Ignores: globs, ignoresDir: newGlobDir(filepath.Join(top, tc.from))}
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
			c := &Config{Ignores: globs, ignoresDir: newGlobDir(filepath.Join(top, "sub"))}
			if got := c.Ignored(filepath.Join(top, filepath.FromSlash(file))); got != want {
				t.Errorf("%q in a submodule ignores %s: %v, want %v", glob, file, got, want)
			}
		}
	}

	globs, err := CompileGlobs([]string{TestFiles})
	if err != nil {
		t.Fatal(err)
	}
	below := &Config{Ignores: globs, ignoresDir: newGlobDir(file("lint"))}
	root := &Config{Ignores: globs, ignoresDir: newGlobDir(top)}
	for _, tc := range []struct {
		name string
		got  bool
		want bool
	}{
		{"below, everywhere", below.IgnoresTests(top), false},
		{"below, in its directory", below.IgnoresTestsIn(file("lint/sub")), true},
		{"below, outside", below.IgnoresTestsIn(file("pkg")), false},
		{"submodule, everywhere", (&Config{Ignores: globs, ignoresDir: newGlobDir(file("sub"))}).IgnoresTests(top), false},
		{"submodule, in it", (&Config{Ignores: globs, ignoresDir: newGlobDir(file("sub"))}).IgnoresTests(file("sub")), true},
		{"root, everywhere", root.IgnoresTests(top), true},
		{"root, in a directory", root.IgnoresTestsIn(file("pkg")), true},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, tc.got, tc.want)
		}
	}
}
