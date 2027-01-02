package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEachFileHasItsNearestConfiguration(t *testing.T) {
	module(t, map[string]string{
		"go.mod":                        "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":                  "rules:\n  govet/unusedresult: error\n",
		"n.go":                          "package m" + badF,
		"services/billing/.golyze.yaml": "rules:\n  govet/unusedresult: off\n",
		"services/billing/main.go":      "package billing" + badF,
	})
	const inBilling = "services/billing/main.go:5 govet/unusedresult\n"
	want := func(code int, want string, args ...string) {
		t.Helper()
		wantOutput(t, places, code, want, append([]string{"run", "--format", "text"}, args...)...)
	}
	want(1, "n.go:5 govet/unusedresult\n", "./...")
	want(1, "n.go:5 govet/unusedresult\n"+inBilling, "--config", ".golyze.yaml", "./...")
	if code, stdout, stderr := run("config", "show", "services/billing/main.go"); code != 0 || !strings.HasPrefix(stdout, "configuration: services/billing/.golyze.yaml\n") {
		t.Errorf("config show: exit %d, %s%s", code, stdout, stderr)
	}
	t.Chdir("services/billing")
	want(1, "../../n.go:5 govet/unusedresult\n", "../../...")
	want(1, "../../n.go:5 govet/unusedresult\n")
	want(0, "", "./...")
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/uncheckd: off\n"})
	t.Chdir("../..")
	if code, stdout, stderr := run("run"); code != 2 || stdout != "" || !strings.Contains(stderr, "services/billing/.golyze.yaml:2: unknown rule") {
		t.Errorf("a typo: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"services/billing/.golyze.yaml": "builds:\n  default: { tags: [x] }\n"})
	if code, stdout, stderr := run("run"); code != 2 || stdout != "" || !strings.Contains(stderr, "different builds") {
		t.Errorf("other build tags: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A command that compares lints all of the module, so that fewer targets do not help when
// its directories have different build tags.
func TestComparingWithBuildTagsOfADirectory(t *testing.T) {
	changedRepo(t)
	const config = "rules:\n  govet/unusedresult: error\n"
	t.Setenv("GOFLAGS", "")
	put(t, map[string]string{
		".golyze.yaml": config, "a/a.go": "package a\n",
		"e2e/.golyze.yaml": config + "builds:\n  default: { tags: [e2e] }\n", "e2e/e.go": "//go:build e2e\n\npackage e2e\n",
	})
	commitAll(t)
	put(t, map[string]string{"a/new.go": "package a" + badF, "e2e/new.go": "//go:build e2e\n\npackage e2e" + badF})
	for command, want := range map[string]string{
		"run --new=HEAD --format=text ./e2e": "e2e/new.go:",
		"run --new ./e2e/...":                "e2e/new.go:",
		"run --new ./e2e/new.go":             "e2e/new.go:",
		"run --new ./a":                      "a/new.go:",
		"baseline ./e2e":                     "no recorded violations",
		"baseline update --base=HEAD ./e2e":  "e2e/new.go:",
	} {
		code, stdout, stderr := run(strings.Fields(command)...)
		_, rest, ok := strings.Cut(stderr, "lints all of the module to compare: run ")
		advised, _, _ := strings.Cut(rest, ", or give both the same tags")
		if code != 2 || !ok || !strings.HasSuffix(advised, " golyze "+command) {
			t.Errorf("golyze %s: exit %d, %s%s", command, code, stdout, stderr)
		} else if out := follow(t, advised); !strings.Contains(out, want) {
			t.Errorf("%s: %s", advised, out)
		}
	}
	// No tags are right for all of these.
	for _, targets := range []string{"./...", "./e2e ./a", "./nosuch"} {
		if code, _, stderr := run(append([]string{"run", "--new"}, strings.Fields(targets)...)...); code != 2 || strings.Contains(stderr, "GOFLAGS") {
			t.Errorf("golyze run --new %s: exit %d, %s", targets, code, stderr)
		}
	}
}

// Both sides of a comparison have the configurations of the working tree, so
// that a rule turned on, or a nested file added, makes nothing old new.
func TestRunChangedUsesTheCurrentNestedConfigurations(t *testing.T) {
	changedRepo(t)
	const off, on = "rules:\n  govet/unusedresult: off\n", "rules:\n  govet/unusedresult: error\n"
	put(t, map[string]string{".golyze.yaml": off, "a/a.go": "package a" + badF, "b/b.go": "package b" + badF, "b/.golyze.yaml": off})
	commitAll(t)
	turnedOn := func(findings, n string) string {
		return checksMore + inOldElsewhere(findings, "govet/unusedresult "+n)
	}
	none := func(what, line, existing string) {
		t.Helper()
		t.Log(what)
		wantSinceHead(t, 0, line+"0 new since HEAD ("+existing+" existing not shown)\n")
	}
	none("off everywhere", "", "0")
	put(t, map[string]string{"a/.golyze.yaml": on, "b/.golyze.yaml": on})
	none("one added and one edited", turnedOn("2 findings", "2"), "2")
	put(t, map[string]string{"a/new.go": "package a\n\nimport \"errors\"\n\nfunc G() { errors.New(\"y\") }\n"})
	wantSinceHead(t, 1, "a/new.go:5 govet/unusedresult\n"+turnedOn("2 findings", "2")+"1 new since HEAD (2 existing not shown)\n")
	if err := os.Remove("a/new.go"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("b", "moved"); err != nil {
		t.Fatal(err)
	}
	none("a directory moved with its configuration", turnedOn("2 findings", "2"), "2")
	if err := os.Rename("moved", "b"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("b/.golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	none("one removed", turnedOn("1 finding", "1"), "1")
	put(t, map[string]string{".golyze.yaml": on})
	none("the root turned on", checksMore+inOldElsewhere("3 findings", "govet/unusedresult 3"), "3")
}

// A directory that is new has no place in the state before the change, where
// the run then starts above it.
func TestRunChangedStartsInANewDirectory(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: off\n"})
	commitAll(t)
	put(t, map[string]string{"new/n.go": "package new" + badF, "new/.golyze.yaml": "rules:\n  govet/unusedresult: error\n"})
	t.Chdir("new")
	wantSinceHead(t, 1, "n.go:5 govet/unusedresult\n1 new since HEAD (0 existing not shown)\n")
}

// golyzeProcess runs golyze in a process of its own: the check of go.mod asks
// go once per process for the main modules.
func golyzeProcess(args ...string) (string, error) {
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "TEST_AS_GOLYZE=1")
	out, err := cmd.CombinedOutput()
	return summarized(string(out)), err
}

// What goes where golyze does not lint says nothing of the configuration of the rest.
func TestRunChangedWithPartOfAPackageMovedOutOfTheRun(t *testing.T) {
	const rules = "rules:\n  govet/unusedresult: error\nignores: [\"**/testdata/**\", \"gen/**\"]\n"
	const other = "\n\n// C is\n// not\n// like\n// the\n// other.\nvar C = 1\n"
	for _, test := range []struct {
		name   string
		before map[string]string
		moves  [][2]string
		after  map[string]string
	}{
		{"a copy in testdata", map[string]string{"p/b.go": "package p" + badF}, [][2]string{{"p/b.go", "p/testdata/b.go"}}, map[string]string{"u/b.go": "package u" + badF}},
		{"a file in an ignored directory", map[string]string{"p/b.go": "package p" + badF, "p/c.go": "package p" + other}, [][2]string{{"p/b.go", "u/b.go"}, {"p/c.go", "gen/c.go"}}, nil},
		{"most files in an ignored directory", map[string]string{"p/b.go": "package p" + badF, "p/c.go": "package p" + other, "p/d.go": "package p\n\n// D is\n// alone.\nfunc D() {}\n"}, [][2]string{{"p/b.go", "u/b.go"}, {"p/c.go", "gen/c.go"}, {"p/d.go", "gen/d.go"}}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			changedRepo(t)
			git(t, "rm", "-q", "-r", ".")
			put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": rules})
			put(t, test.before)
			commitAll(t)
			for _, m := range test.moves {
				if err := os.MkdirAll(filepath.Dir(m[1]), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(m[0], m[1]); err != nil {
					t.Fatal(err)
				}
			}
			put(t, test.after)
			wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n")
		})
	}
}

// A package that moved is linted, as it was, with what applies to it now: the
// .golyze.yaml nearest to its new place, and the globs that name that place.
func TestRunChangedFollowsAMovedPackage(t *testing.T) {
	const off, on = "rules:\n  govet/unusedresult: off\n", "rules:\n  govet/unusedresult: error\n"
	const onInX = off + "overrides:\n  - files: [\"x/**\"]\n    rules: { govet/unusedresult: error }\n"
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		from, to      string
		args          []string
		existing      string
		more          bool // golyze run did not report the finding before
	}{
		{"into a new directory with a configuration", map[string]string{".golyze.yaml": on, "in/a/a.go": "package a" + badF, "in/b/b.go": "package b" + badF},
			map[string]string{"in/old/.golyze.yaml": off}, "in/a", "in/old/a", nil, "1", false},
		{"below a configuration that was there", map[string]string{".golyze.yaml": off, "strict/.golyze.yaml": on, "strict/s.go": "package strict" + badF, "a/a.go": "package a" + badF},
			nil, "a", "strict/a", nil, "2", true},
		{"to where a glob applies", map[string]string{".golyze.yaml": onInX, "a/a.go": "package a" + badF}, nil, "a", "x/a", nil, "1", true},
		{"to where a glob of --config applies", map[string]string{".golyze.yaml": off, "all.yaml": onInX, "a/a.go": "package a" + badF}, nil, "a", "x/a", []string{"--config", "all.yaml"}, "1", true},
		{"with a configuration that extends", map[string]string{".golyze.yaml": onInX, "a/a.go": "package a" + badF, "a/.golyze.yaml": "extends: [../.golyze.yaml]\n"},
			map[string]string{"x/y/a/.golyze.yaml": "extends: [../../../.golyze.yaml]\n"}, "a", "x/y/a", nil, "1", true},
		{"as git does not see, with the directory", map[string]string{".golyze.yaml": off, "in/a/a.go": "package a" + badF, "in/b/b.go": "package b\n\n// B is\n// left\n// as it was.\nvar B = 1\n"},
			map[string]string{"new/.golyze.yaml": on, "new/a/a.go": "package a" + badF + "\ntype T struct{ A, B, C, D, E, F, G, H, I, J, K, L int }\n\nfunc (t T) Sum() int { return t.A + t.B + t.C + t.D + t.E + t.F + t.G }\n"}, "in", "new", nil, "1", true},
		{"above another that is gone", map[string]string{".golyze.yaml": on, "main.go": "package main\n\nfunc main() {}\n", "util/u.go": "package util" + badF, "x/x.go": "package x\n"},
			map[string]string{"cmd/app/.golyze.yaml": off, "util/u.go": "", "x/x.go": "package x" + badF}, "main.go", "cmd/app/main.go", nil, "1", false},
		{"next to another that is gone", map[string]string{".golyze.yaml": on, "in/a/a.go": "package a\n", "in/util/u.go": "package util" + badF, "x/x.go": "package x\n"},
			map[string]string{"new/.golyze.yaml": off, "x/x.go": "package x" + badF, "in/util/u.go": ""}, "in/a", "new/a", nil, "1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			git(t, "rm", "-q", "-r", ".")
			put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"})
			put(t, tc.before)
			commitAll(t)
			if err := os.MkdirAll(filepath.Dir(tc.to), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(tc.from, tc.to); err != nil {
				t.Fatal(err)
			}
			for name, text := range tc.after {
				if text != "" {
					put(t, map[string]string{name: text})
				} else if err := os.RemoveAll(strings.Split(name, "/")[0]); err != nil {
					t.Fatal(err)
				}
			}
			// The second run has the cache of the first.
			for range 2 {
				out, err := golyzeProcess(append([]string{"run", "--new=HEAD"}, tc.args...)...)
				want := "0 new since HEAD (" + tc.existing + " existing not shown)\n"
				if tc.more {
					want = checksMore + inOldElsewhere("1 finding", "govet/unusedresult 1") + want
				}
				if err != nil || withoutNote(withoutNoRule(out)) != want {
					t.Errorf("%v\n%swant\n%s", err, out, want)
				}
			}
		})
	}
}

// A module can move and leave a Go file, and with it a package, behind.
func TestRunChangedFollowsGoModAlone(t *testing.T) {
	changedRepo(t)
	git(t, "rm", "-q", "-r", ".")
	put(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "m.go": "package m" + badF, "tool.go": "package m\n\nvar Tool = 1\n"})
	commitAll(t)
	if err := os.Mkdir("backend", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "m.go"} {
		if err := os.Rename(name, filepath.Join("backend", name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir("backend")
	if out, err := golyzeProcess("run", "--new=HEAD"); err != nil || withoutNote(out) != "0 new since HEAD (1 existing not shown)\n" {
		t.Errorf("%v\n%s", err, out)
	}
}

// A configuration can apply to files that only the state before had.
func TestRunChangedWithAMistakeThatAppliesOnlyBefore(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"a/a.go": "package a" + badF, "gone/g.go": "package gone\n"})
	commitAll(t)
	put(t, map[string]string{"gone/.golyze.yaml": "rules:\n  govet/uncheckd: off\n"})
	if err := os.Remove("gone/g.go"); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 2 || stdout != "" || !strings.Contains(stderr, "gone/.golyze.yaml:2: unknown rule") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// Whether a package went with its directory depends on the working tree, which
// a run on the state before, with the cache of another one, must notice.
func TestRunChangedFindsAPackageThatFollowsItsDirectory(t *testing.T) {
	changedRepo(t)
	const off, on = "rules:\n  govet/unusedresult: off\n", "rules:\n  govet/unusedresult: error\n"
	put(t, map[string]string{".golyze.yaml": off, "in/a/a.go": "package a" + badF, "in/util/u.go": "package util" + badF})
	commitAll(t)
	if err := os.Mkdir("new", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename("in/a", "new/a"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll("in"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"new/.golyze.yaml": on})
	without := checksMore + inOldElsewhere("1 finding", "govet/unusedresult 1") + "0 new since HEAD (1 existing not shown)\n"
	with := checksMore + inOldElsewhere("2 findings", "govet/unusedresult 2") + "0 new since HEAD (2 existing not shown)\n"
	wantSinceHead(t, 0, without)
	put(t, map[string]string{"new/util/u.go": "package util" + badF + "\ntype T struct{ A, B, C, D, E, F, G, H, I, J, K, L int }\n\nfunc (t T) Sum() int { return t.A + t.B + t.C + t.D + t.E + t.F + t.G }\n"})
	wantSinceHead(t, 0, with)
	if err := os.RemoveAll("new/util"); err != nil {
		t.Fatal(err)
	}
	wantSinceHead(t, 0, without)
}
