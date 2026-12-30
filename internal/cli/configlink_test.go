package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	dropsError = "package p\n\nimport \"errors\"\n\nfunc F() {\n\terrors.New(\"a\")\n}\n"
	linkConfig = "overrides:\n  - files: [\"api/**\"]\n    rules:\n      govet/unusedresult: error\nignores: [\"api/gen/**\"]\n"
)

// throughLink runs a test in a repository and in a link to it, with the --config of
// each. Of its three packages, ci.yaml turns the rule on for api alone.
func throughLink(t *testing.T, test func(t *testing.T, config string)) {
	for _, from := range []string{"real", "link"} {
		for _, config := range []string{"real", "link"} {
			t.Run("in "+from+" with the configuration in "+config, func(t *testing.T) {
				ownGit(t)
				module(t, map[string]string{
					"real/go.mod":       goMod,
					"real/ci.yaml":      linkConfig,
					"real/api/a.go":     dropsError,
					"real/api/gen/g.go": dropsError,
					"real/lib/l.go":     dropsError,
				})
				if err := os.Symlink("real", "link"); err != nil {
					t.Skip(err)
				}
				top, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				// A relative path would leave out the link.
				t.Chdir(filepath.Join(top, from))
				git(t, "init", "-q")
				commitAll(t)
				test(t, filepath.Join(top, config, "ci.yaml"))
			})
		}
	}
}

func TestRunWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		wantRun(t, "all", 1, "api/a.go:6 govet/unusedresult\n", "--config", config, "./...")
	})
}

func TestRunNewWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		more := map[string]string{}
		for _, name := range []string{"api/a.go", "api/gen/g.go", "lib/l.go"} {
			more[name] = dropsError + "\nfunc G() {\n\terrors.New(\"b\")\n}\n"
		}
		put(t, more)
		wantSinceHead(t, 1, "api/a.go:10 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n", "--config", config)
	})
}

func TestConfigShowWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		shown, err := filepath.Rel(dir, config)
		if err != nil {
			t.Fatal(err)
		}
		for file, want := range map[string]string{
			"api/a.go":     shown + ":4 (overrides: api/**)",
			"api/gen/g.go": "not linted: ",
		} {
			code, stdout, stderr := run("config", "show", "--config", config, file)
			if code != 0 || !strings.HasPrefix(stdout, "configuration: "+shown+"\n") || !strings.Contains(stdout, want) {
				t.Errorf("%s: exit %d, want %q in\n%s%s", file, code, want, stdout, stderr)
			}
		}
		if _, stdout, _ := run("config", "show", "--config", config, "lib/l.go"); strings.Contains(stdout, "govet/") {
			t.Errorf("lib/l.go has the rule:\n%s", stdout)
		}
	})
}

func TestBaselineWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		entries := record(t, 0, "recorded 1 finding in FILE\n", "--config", config)
		if want := "api:F@a.go:govet/unusedresult 1\n"; entries != want {
			t.Errorf("recorded\n%swant\n%s", entries, want)
		}
		wantRun(t, "recorded", 0, "0 findings (1 in the baseline not shown)\n", "--config", config)
	})
}

func TestBaselineUpdateWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		record(t, 0, "recorded 1 finding in FILE\n", "--config", "ci.yaml")
		put(t, map[string]string{"api/a.go": "package p\n\nfunc F() {}\n"})
		updated(t, "govet/unusedresult: no recorded violations left\n", "--config", config)
	})
}

// The .golyze.yaml is above the module, and nothing is above the link to it.
func TestConfigurationAboveALinkedModule(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{
		"repo/.golyze.yaml": "overrides:\n  - files: [\"svc/api/**\"]\n    rules:\n      govet/unusedresult: error\n",
		"repo/svc/go.mod":   goMod,
		"repo/svc/api/a.go": dropsError,
		"repo/svc/lib/l.go": dropsError,
	})
	if err := os.Symlink("repo/svc", "link"); err != nil {
		t.Skip(err)
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(top, "repo"))
	git(t, "init", "-q")
	commitAll(t)
	t.Chdir(filepath.Join(top, "link"))
	const found = "api/a.go:6 govet/unusedresult\n"
	wantRun(t, "all", 1, found)
	wantRun(t, "from the cache", 1, found)
	put(t, map[string]string{"api/a.go": dropsError + "\nfunc G() {\n\terrors.New(\"b\")\n}\n"})
	wantSinceHead(t, 1, "api/a.go:10 govet/unusedresult\n1 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{"../.golyze.yaml": "rules: {}\n"})
	wantRun(t, "the configuration changed", 0, "")
}

// A package that is a link out of its module, and a module whose .golyze.yaml is beside
// the link to it, keep the one that their path names.
func TestConfigurationBesideALink(t *testing.T) {
	const holdsAny = "package p\n\nvar V interface{}\n"
	module(t, map[string]string{
		// A rule that is off without a .golyze.yaml.
		"app/.golyze.yaml": "rules:\n  modernize/any: error\n",
		"app/go.mod":       goMod,
		"app/a.go":         "package m\n",
		"shared/pkg/a.go":  holdsAny,
		"other/svc/go.mod": goMod,
		"other/svc/a.go":   holdsAny,
	})
	for name, to := range map[string]string{"app/pkg": "../shared/pkg", "app/svc": "../other/svc"} {
		if err := os.Symlink(to, name); err != nil {
			t.Skip(err)
		}
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(top, "app"))
	wantRun(t, "a package", 1, "pkg/a.go:3 modernize/any\n", "./pkg")
	t.Chdir(filepath.Join(top, "app/svc"))
	wantRun(t, "a module", 1, "a.go:3 modernize/any\n1 finding can be fixed with --fix\n")
}

// TestConfigurationAboveARetargetedLink leads a link to a module elsewhere and back.
// No file changes with it, not even a time.
func TestConfigurationAboveARetargetedLink(t *testing.T) {
	module(t, map[string]string{
		"one/.golyze.yaml": "rules:\n  govet/unusedresult: error\n",
		"one/svc/go.mod":   goMod,
		"one/svc/a.go":     dropsError,
		"two/.golyze.yaml": "rules: {}\n",
		"two/svc/go.mod":   goMod,
		"two/svc/a.go":     dropsError,
	})
	for _, name := range []string{"svc/go.mod", "svc/a.go"} {
		info, err := os.Stat("one/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes("two/"+name, info.ModTime(), info.ModTime()); err != nil {
			t.Fatal(err)
		}
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	for _, tc := range []struct {
		what, to string
		code     int
		want     string
	}{
		{"a link to the first", "one/svc", 1, "a.go:6 govet/unusedresult\n"},
		{"a link to the second", "two/svc", 0, ""},
		{"a link to the first again", "one/svc", 1, "a.go:6 govet/unusedresult\n"},
	} {
		t.Chdir(top)
		_ = os.Remove(link)
		if err := os.Symlink(tc.to, link); err != nil {
			t.Skip(err)
		}
		t.Chdir(link)
		wantRun(t, tc.what, tc.code, tc.want)
	}
}

// A linked package below the run directory is led elsewhere. The names and the
// imports of its files stay, so that the run lists them as before.
func TestConfigurationAboveARetargetedPackage(t *testing.T) {
	const src = dropsError + "\nvar V interface{}\n"
	module(t, map[string]string{
		"app/go.mod":       goMod,
		"app/a.go":         "package m\n",
		"one/.golyze.yaml": "rules:\n  govet/unusedresult: error\n",
		"one/pkg/a.go":     src,
		"two/.golyze.yaml": "rules:\n  modernize/any: error\n",
		"two/pkg/a.go":     src,
	})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ what, to, want string }{
		{"a link to the first", "../one/pkg", "pkg/a.go:6 govet/unusedresult\n"},
		{"a link to the second", "../two/pkg", "pkg/a.go:9 modernize/any\n"},
		{"a link to the first again", "../one/pkg", "pkg/a.go:6 govet/unusedresult\n"},
	} {
		t.Chdir(filepath.Join(top, "app"))
		_ = os.Remove("pkg")
		if err := os.Symlink(tc.to, "pkg"); err != nil {
			t.Skip(err)
		}
		wantRun(t, tc.what, 1, tc.want, "./pkg")
	}
}

// TestGlobsThatNameALink has globs by a path that no file goes by, since each is found
// by the one without links.
func TestGlobsThatNameALink(t *testing.T) {
	for _, tc := range []struct{ glob, write string }{
		{"../link/api/**", "api/**"},
		{"alias/gen/**", "api/gen/**"},
	} {
		t.Run(tc.glob, func(t *testing.T) {
			module(t, map[string]string{
				"real/go.mod":       goMod,
				"real/.golyze.yaml": "rules:\n  govet/unusedresult: error\nignores: [\"" + tc.glob + "\"]\n",
				"real/api/gen/g.go": dropsError,
			})
			for link, to := range map[string]string{"link": "real", "real/alias": "api"} {
				if err := os.Symlink(to, link); err != nil {
					t.Skip(err)
				}
			}
			for _, from := range []string{"link", "../real"} {
				t.Chdir(from)
				if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, `.golyze.yaml: ignores: line 3: the glob "`+tc.glob+`" matches no file: `) || !strings.Contains(stderr, `so write "`+tc.write+`"`) {
					t.Errorf("from %s: exit %d, %s", from, code, stderr)
				}
			}
		})
	}
}

// TestGlobsBelowALinkToADirectory has a link in the repository, whose files are those of
// api, and one that leads out of it. No file changes when a link leads elsewhere.
func TestGlobsBelowALinkToADirectory(t *testing.T) {
	const api, ext = "api/a.go:6 govet/unusedresult\n", "ext/a.go:6 govet/unusedresult\n"
	module(t, map[string]string{
		"repo/go.mod":       goMod,
		"repo/.golyze.yaml": "overrides:\n  - files: [\"api/**\", \"ext/**\"]\n    rules:\n      govet/unusedresult: error\n",
		"repo/api/a.go":     dropsError,
		"repo/lib/a.go":     dropsError,
		"other/a.go":        dropsError,
	})
	info, err := os.Stat("repo/api/a.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes("repo/lib/a.go", info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	t.Chdir("repo")
	if err := os.Symlink("../other", "ext"); err != nil {
		t.Skip(err)
	}
	for _, tc := range []struct{ to, want string }{{"api", api + ext}, {"lib", ext}, {"api", api + ext}} {
		_ = os.Remove("alias")
		if err := os.Symlink(tc.to, "alias"); err != nil {
			t.Fatal(err)
		}
		wantRun(t, "alias leads to "+tc.to, 1, tc.want, "./alias", "./ext")
	}
}

// The files that an extended configuration is about are the same with and without git,
// and also when its directory and the module are repositories of their own.
func TestExtendedConfigurationBesideTheModule(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{
		"lint/base.yaml":   "rules:\n  govet/unusedresult: error\nignores: [\"**/*.go\", \"../svc/gen/**\"]\n",
		"svc/.golyze.yaml": "extends: [../lint/base.yaml]\n",
		"svc/go.mod":       goMod,
		"svc/a.go":         dropsError,
		"svc/gen/g.go":     dropsError,
	})
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, repository := range []string{"", ".", "lint", "svc"} {
		if repository != "" {
			t.Chdir(filepath.Join(top, repository))
			git(t, "init", "-q")
		}
		t.Chdir(filepath.Join(top, "svc"))
		wantRun(t, "git init in "+repository, 1, "a.go:6 govet/unusedresult\n")
	}
}

// A configuration can be for repositories that it is not in.
func TestRunWithAConfigurationOutsideTheRepository(t *testing.T) {
	ownGit(t)
	module(t, map[string]string{
		"shared/ci.yaml": "overrides:\n  - files: [\"**/*.go\"]\n    rules:\n      govet/unusedresult: error\n",
		"repo/go.mod":    goMod,
		"repo/a.go":      dropsError,
	})
	t.Chdir("repo")
	wantRun(t, "without git", 1, "a.go:6 govet/unusedresult\n", "--config", "../shared/ci.yaml")
	git(t, "init", "-q")
	wantRun(t, "with git", 1, "a.go:6 govet/unusedresult\n", "--config", "../shared/ci.yaml")
}

// TestConfigurationThroughAnotherLink leads the link of --config elsewhere and back.
// No file changes with it, not even a time: the copy has those of the original.
func TestConfigurationThroughAnotherLink(t *testing.T) {
	module(t, map[string]string{
		"real/go.mod":   goMod,
		"real/ci.yaml":  linkConfig,
		"real/api/a.go": dropsError,
		"real/lib/l.go": dropsError,
		"copy/go.mod":   goMod,
		"copy/ci.yaml":  linkConfig,
	})
	info, err := os.Stat("real/ci.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes("copy/ci.yaml", info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(top, "link")
	config := filepath.Join(link, "ci.yaml")
	lead := func(to string) {
		t.Helper()
		_ = os.Remove(link)
		if err := os.Symlink(to, link); err != nil {
			t.Skip(err)
		}
	}
	t.Chdir(filepath.Join(top, "real"))
	const found = "api/a.go:6 govet/unusedresult\n"
	for _, tc := range []struct {
		what string
		edit func()
	}{
		{"without an edit", func() {}},
		// The result of the run is not used then, but those of its packages are.
		{"after an edit of another package", func() {
			src, err := os.ReadFile("lib/l.go")
			if err != nil {
				t.Fatal(err)
			}
			put(t, map[string]string{"lib/l.go": string(src) + "\n// Another line.\n"})
		}},
	} {
		lead("real")
		wantRun(t, "a link to the repository", 1, found, "--config", config)
		lead("copy")
		tc.edit()
		wantRun(t, "a link to a copy "+tc.what, 0, "", "--config", config)
		lead("real")
		tc.edit()
		wantRun(t, "a link to the repository again "+tc.what, 1, found, "--config", config)
	}
}

// From below a link, .. does not lead where the path assumes.
func TestConfigPathsFromBelowALink(t *testing.T) {
	module(t, map[string]string{
		"other/go.mod":       goMod,
		"other/o.go":         "package o\n",
		"other/.golyze.yaml": "rules:\n  modernize/any: error\nignores: [\"gen/**\"]\n",
		"other/sub/s.go":     "package sub\n",
		"other/gen/g.go":     "package gen\n",
		"deep/er/x":          "",
	})
	if err := os.Symlink("../../other", "deep/er/link"); err != nil {
		t.Skip(err)
	}
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if top, err = filepath.EvalSymlinks(top); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(top, "other", ".golyze.yaml")
	for _, tc := range []struct {
		from, want string
		args       []string
	}{
		{"deep/er/link", config, []string{"config", "show", "--config", config, "o.go"}},
		{"deep/er/link", config, []string{"explain", "--config", config, "modernize/any"}},
		{"deep/er/link", "not linted: ignores \"gen/**\" (" + config + ":3)", []string{"config", "show", "--config", config, "gen/g.go"}},
		// Of the ways to name the module, that of the working directory counts.
		{"deep/er/link", ".golyze.yaml", []string{"config", "show", filepath.Join(top, "other", "o.go")}},
		// Here .. leads to the same file, so the path stays short.
		{"deep/er/link/sub", "../.golyze.yaml", []string{"config", "show", "s.go"}},
		{"deep/er/link/sub", "../.golyze.yaml", []string{"explain", "modernize/any"}},
	} {
		t.Chdir(filepath.Join(top, tc.from))
		code, stdout, stderr := run(tc.args...)
		want := tc.want
		switch {
		case tc.args[0] == "explain":
			want = "(" + want + ":2)"
		case !strings.HasPrefix(want, "not linted:"):
			want = "configuration: " + want + "\n"
		}
		if code != 0 || !strings.Contains(stdout, want) {
			t.Errorf("in %s, %v: exit %d, want %q in\n%s%s", tc.from, tc.args, code, want, stdout, stderr)
		}
	}
}
