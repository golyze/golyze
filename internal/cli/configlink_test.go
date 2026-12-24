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

func TestBaselineRecordWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		entries := record(t, 0, "recorded 1 finding in FILE\n", "--config", config)
		if want := "  \"api:F:govet/unusedresult\": 1\n"; entries != want {
			t.Errorf("recorded\n%swant\n%s", entries, want)
		}
		wantRun(t, "recorded", 0, "0 findings (1 in the baseline not shown)\n", "--config", config)
	})
}

func TestBaselineCompactWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		record(t, 0, "recorded 1 finding in FILE\n", "--config", "ci.yaml")
		put(t, map[string]string{"api/a.go": "package p\n\nfunc F() {}\n"})
		code, stdout, stderr := run("baseline", "compact", "--config", config)
		if want := "folded in 1 approval file; the baseline has 0 findings, 1 fewer than before\n"; code != 0 || stdout != want {
			t.Errorf("golyze baseline compact: exit %d\n%s%swant\n%s", code, stdout, stderr, want)
		}
	})
}

func TestApproveWithAConfigurationThroughALink(t *testing.T) {
	throughLink(t, func(t *testing.T, config string) {
		suppressed := strings.Replace(dropsError, "(\"a\")", "(\"a\") //golyze:ignore govet/unusedresult -- x", 1)
		put(t, map[string]string{"api/a.go": suppressed, "api/gen/g.go": suppressed})
		for dir, want := range map[string]int{"api": 0, "api/gen": 2} {
			if code, stdout, stderr := run("approve", dir+":F:govet/unusedresult", "--reason", "x", "--config", config); code != want {
				t.Errorf("%s: exit %d, want %d\n%s%s", dir, code, want, stdout, stderr)
			}
		}
	})
}

// TestGlobsThatNameALink runs in the link with the configuration in the repository,
// where the paths of the files start with ../link. In the repository they do not.
func TestGlobsThatNameALink(t *testing.T) {
	const (
		on    = "rules:\n  govet/unusedresult: error\nignores: "
		files = "ignores: []\noverrides:\n  - rules:\n      govet/unusedresult: error\n    files: "
		api   = "api/a.go:6 govet/unusedresult\n"
		gen   = "api/gen/g.go:6 govet/unusedresult\n"
		lib   = "lib/l.go:6 govet/unusedresult\n"
	)
	for _, tc := range []struct{ config, inLink, inReal string }{
		{files + "[\"../link/api/**\"]", api + gen, ""},
		{files + "[\"../link/api/**\", \"!api/gen/**\"]", api, ""},
		{files + "[\"api/**\", \"!../link/api/gen/**\"]", api, api + gen},
		{on + "[\"../link/api/**\"]", lib, api + gen + lib},
		{on + "[\"../link/api/**\", \"!api/gen/**\"]", gen + lib, api + gen + lib},
		// The directory link is not in the repository.
		{on + "[\"**/link/**\"]", api + gen + lib, api + gen + lib},
		{files + "[\"**/*.go\", \"!**/link/**\"]", api + gen + lib, api + gen + lib},
	} {
		t.Run(tc.config, func(t *testing.T) {
			module(t, map[string]string{
				"real/go.mod":       goMod,
				"real/ci.yaml":      tc.config + "\n",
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
			// One cache has the results of both.
			for _, from := range []string{"link", "real", "link"} {
				want := tc.inLink
				if from == "real" {
					want = tc.inReal
				}
				t.Chdir(filepath.Join(top, from))
				wantRun(t, "in "+from, min(1, len(want)), want, "--config", filepath.Join(top, "real/ci.yaml"), "./...")
			}
		})
	}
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
