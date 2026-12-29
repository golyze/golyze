package cli

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// What an error says to run must work as it is printed.
func TestCommandsAboveTheModulesOfAWorkspace(t *testing.T) {
	const code = "package p\n\nimport \"errors\"\n\nfunc A() {\n\terrors.New(\"a\")\n}\n"
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	// refused runs a command that fails and returns what the message says after the
	// directory.
	refused := func(t *testing.T, args ...string) string {
		t.Helper()
		got, stdout, stderr := run(args...)
		first, _, _ := strings.Cut(stderr, "\n")
		_, hint, ok := strings.Cut(first, " or above it")
		if got != 2 || !ok || !strings.HasPrefix(first, "golyze: there is no go.mod in ") {
			t.Errorf("golyze %s: exit %d\n%s%s", strings.Join(args, " "), got, stdout, stderr)
		}
		return filepath.ToSlash(hint)
	}

	ownGit(t)
	textFormat(t)
	module(t, map[string]string{
		"go.work": workspaceOf("./a", "./b", "./c"), "docs/x.md": "", ".golyze.yaml": "extends: [golyze:recommended]\n",
		"a/go.mod": mod("a"), "a/a.go": code, "b/go.mod": mod("b"), "b/b.go": code,
		"c/go.mod": mod("c"), // without Go code, which is an error as ./c/...
	})
	git(t, "init", "-q", "-b", "main")
	git(t, "add", ".")
	git(t, "commit", "-q", "-m", "x")
	git(t, "remote", "add", "origin", ".")
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "branch", "work") // golyze run --new work is refused for it

	const last = "b/b.go:6:2: "
	for _, tc := range []struct {
		dir, args, use string
		path           string // a file to create for the case
		code           int    // of use
		out            string // in what use prints
	}{
		{args: "run", use: "run work", code: 1, out: last},
		{args: "run ./... --deny-warnings", use: "run work --deny-warnings", code: 1, out: last},
		{args: "run --new", use: "run work --new", out: "0 new since origin/main"},
		{args: "run --format=json --new=main --rules staticcheck/SA4017", use: "run work --format=json --new=main --rules staticcheck/SA4017", out: `"Issues":[]`},
		{args: "baseline --rules staticcheck/SA4017", use: "baseline work --rules staticcheck/SA4017", out: "no recorded violations\n"},
		{dir: "docs", args: "run", use: "run work", code: 1, out: last},
		{args: "run", path: "work", use: "run ./a/... ./b/...", code: 1, out: last},
		{args: "run", path: "work/x.md", use: "run ./a/... ./b/...", code: 1, out: last},
		{args: "baseline update --base main", use: "baseline update work --base main", out: "staticcheck/SA4017: 1 more in b\n"},
	} {
		t.Run(strings.TrimSpace(tc.dir+" "+tc.args+" "+tc.path), func(t *testing.T) {
			if tc.path != "" {
				put(t, map[string]string{tc.path: ""})
				defer func() {
					if err := os.RemoveAll("work"); err != nil {
						t.Error(err)
					}
				}()
			}
			if tc.dir != "" {
				t.Chdir(tc.dir)
			}
			if got, want := refused(t, strings.Fields(tc.args)...), ": for all modules of the workspace, run: golyze "+tc.use; got != want {
				t.Errorf("golyze %s says %q, want %q", tc.args, got, want)
			}
			if got, stdout, stderr := run(strings.Fields(tc.use)...); got != tc.code || !strings.Contains(filepath.ToSlash(stdout), tc.out) {
				t.Errorf("golyze %s: exit %d, want %d with %q\n%s%s", tc.use, got, tc.code, tc.out, stdout, stderr)
			}
		})
	}
	for _, args := range []string{"rule stats", "rule demote", "rule held staticcheck/SA4017", "rule sample staticcheck/SA4017"} {
		words := strings.Fields(args)
		want := ": run golyze " + strings.Join(words[:2], " ") + " in a module of the workspace, such as a or b"
		if got := refused(t, words...); got != want {
			t.Errorf("golyze %s says %q, want %q", args, got, want)
		}
	}

	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	flags := []string{"--config", "it's a.yaml", "--new=HEAD~1", "--rules=a/b,c/d"}
	_, line, _ := strings.Cut(noModuleHere(errors.New("no workspace"), dir, "run", flags).Error(), "golyze run work ")
	out, err := exec.Command("sh", "-c", `printf '%s\n' `+line).Output()
	if want := strings.Join(flags, "\n") + "\n"; err != nil || string(out) != want {
		t.Errorf("a shell takes %s for %q, %v, want %q", line, out, err, want)
	}

	put(t, map[string]string{"go.mod": mod("root"), "r.go": "package root\n"})
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, "go.work does not use this module") {
		t.Errorf("golyze run in a module that go.work does not use: exit %d, stderr %q", code, stderr)
	}
	put(t, map[string]string{"go.work": workspaceOf(".", "./a", "./b", "./c")})
	for _, args := range [][]string{{"run"}, {"baseline"}, {"baseline", "update"}, {"rule", "stats"}} {
		if code, stdout, stderr := run(args...); code != 0 || strings.Contains(stdout+stderr, "workspace") {
			t.Errorf("golyze %s in a module of the root: exit %d\n%s%s", strings.Join(args, " "), code, stdout, stderr)
		}
	}
}

// Without the settings of the run, the command would check another build and pass.
func TestCommandsAboveTheModulesOfAWorkspaceKeepTheBuild(t *testing.T) {
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	files := map[string]string{
		"go.work": workspaceOf("./a"), "with b.work": workspaceOf("./a", "./b"), ".golyze.yaml": "rules:\n  govet/printf: error\n",
		"a/go.mod": mod("a"), "a/a.go": "package a\n", "b/go.mod": mod("b"), "b/b.go": "package b\n",
	}
	changed := map[string]string{
		"a/tag.go": "//go:build integration\n\npackage a\n", "a/not.go": "//go:build !slow\n\npackage a\n", "a/x_plan9.go": "package a\n", "b/c.go": "package b\n",
	}
	maps.Copy(files, changed)
	branch(t, files)
	for name, code := range changed {
		put(t, map[string]string{name: code + "\nimport \"fmt\"\n\nfunc init() { fmt.Printf(\"%d\", \"x\") }\n"})
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "with b.work")

	names := []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS", "GOWORK"}
	set := func(t *testing.T, env []string) {
		t.Helper()
		for _, name := range names {
			t.Setenv(name, "")
		}
		for _, kv := range env {
			name, value, _ := strings.Cut(kv, "=")
			t.Setenv(name, value)
		}
	}
	for _, tc := range []struct {
		name string
		env  []string
		want string   // in front of golyze
		new  []string // the files with a new finding
	}{
		{name: "nothing", new: []string{"a/not.go"}},
		{name: "what go has without it", env: []string{"GOOS=" + runtime.GOOS, "GOARCH=" + runtime.GOARCH}, new: []string{"a/not.go"}},
		{name: "a tag that brings a file in", env: []string{"GOFLAGS=-tags=integration"}, want: "GOFLAGS=-tags=integration ", new: []string{"a/not.go", "a/tag.go"}},
		{name: "a tag that only leaves one out", env: []string{"GOFLAGS=-tags=slow"}, want: "GOFLAGS=-tags=slow "},
		{name: "two flags", env: []string{"GOFLAGS=-mod=readonly -tags=slow,integration"}, want: "GOFLAGS='-mod=readonly -tags=slow,integration' ", new: []string{"a/tag.go"}},
		{name: "another system", env: []string{"GOOS=plan9", "GOARCH=386"}, want: "GOOS=plan9 GOARCH=386 ", new: []string{"a/not.go", "a/x_plan9.go"}},
		{name: "another workspace", env: []string{"GOWORK=" + other}, want: "GOWORK=" + baseline.ShellQuote(other) + " ", new: []string{"a/not.go", "b/c.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(t, tc.env)
			code, _, stderr := run("run", "--new=main")
			_, line, _ := strings.Cut(strings.Split(stderr, "\n")[0], ", run: ")
			if want := tc.want + "golyze run work --new=main"; code != 2 || line != want {
				t.Fatalf("exit %d, says to run %q, want %q\n%s", code, line, want, stderr)
			}
			// The shell of whoever pastes the command has none of the settings.
			set(t, nil)
			script := "golyze() { "
			for _, name := range names {
				script += `echo "` + name + `=$` + name + `"; `
			}
			out, err := exec.Command("sh", "-c", script+`printf '%s\n' "$@"; }; `+line).Output()
			if err != nil {
				t.Fatalf("a shell cannot run %s: %v", line, err)
			}
			words := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
			set(t, words[:len(names)])
			_, stdout, stderr := run(words[len(names):]...)
			var got []string
			for l := range strings.Lines(filepath.ToSlash(stdout)) {
				if file, _, ok := strings.Cut(l, ":"); ok && strings.Contains(l, "(govet/printf)") {
					got = append(got, file)
				}
			}
			if !slices.Equal(got, tc.new) || !strings.Contains(stdout, " new since main") {
				t.Errorf("%s finds something new in %q, want %q\n%s%s", line, got, tc.new, stdout, stderr)
			}
		})
	}

	set(t, []string{"GOFLAGS=-tags=integration"})
	for args, want := range map[string]string{
		"baseline":        ", run: GOFLAGS=-tags=integration golyze baseline work\n",
		"baseline update": ", run: GOFLAGS=-tags=integration golyze baseline update work\n",
		"rule stats":      ": run GOFLAGS=-tags=integration golyze rule stats in a module of the workspace, such as a\n",
	} {
		if code, _, stderr := run(strings.Fields(args)...); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("golyze %s: exit %d, want %q in\n%s", args, code, want, stderr)
		}
	}
}

func TestCommandsInNoModuleWithNothingToName(t *testing.T) {
	const mod = "module example.com/a\n\ngo 1.27\n"
	for name, files := range map[string]map[string]string{
		"no workspace":             {"a/go.mod": mod, "a/a.go": "package a\n"},
		"a workspace without code": {"go.work": workspaceOf("./a"), "a/go.mod": mod},
	} {
		module(t, files)
		for args, want := range map[string]string{
			"baseline":        "or above it: run this in the module that has the baseline\n",
			"baseline update": "or above it: run this in the module that has the baseline\n",
			"rule stats":      "or above it\n",
			"run":             "golyze: ./... matches no packages: ",
		} {
			if code, stdout, stderr := run(strings.Fields(args)...); code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("%s: golyze %s: exit %d, want %q in\n%s%s", name, args, code, want, stdout, stderr)
			}
		}
	}
}

func TestInitNamesTheTargetsForOtherBuilds(t *testing.T) {
	const windows = "\n\nfunc F() {}\n"
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	tree := map[string]string{
		"go.work":  workspaceOf("./a", "./b", "./c", "./d"),
		"a/go.mod": mod("a"), "a/a.go": "package a\n", "a/a_windows.go": "package a" + windows,
		"b/go.mod": mod("b"), "b/b.go": "package b\n",
		"c/go.mod": mod("c"), "c/c_windows.go": "package c" + windows,
		"d/go.mod": mod("d"),
	}
	const then = " there, or here with GOOS=windows.\n"
	initRepo(t, tree)
	wantInit(t, 0, "run golyze baseline update work"+then)
	initRepo(t, tree)
	put(t, map[string]string{"b/.golyze.yaml": "extends: [golyze:recommended]\n"}) // set up already
	wantInit(t, 0, "run golyze baseline update ./a/... ./c/..."+then)
}
