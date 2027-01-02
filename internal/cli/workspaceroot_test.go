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

	"github.com/golyze/golyze/internal/escape"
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
		dir, args string
		path      string // a file to create for the case
		use       string // the command that golyze names instead
		code      int    // of use, or args without one
		out       string // in what that prints
	}{
		{args: "run", code: 1, out: last},
		{args: "run ./... --deny-warnings", use: "run --deny-warnings", code: 1, out: last},
		{args: "run --new", out: "0 new since origin/main"},
		{args: "run --format=json --new=main --rules staticcheck/SA4017", out: `"Issues":[]`},
		{args: "baseline --rules staticcheck/SA4017", out: "no recorded violations\n"},
		{dir: "docs", args: "run", code: 1, out: "../" + last},
		{args: "run", path: "work", code: 1, out: last},
		{args: "run", path: "work/x.md", code: 1, out: last},
		{args: "baseline update --base main", out: "staticcheck/SA4017: 1 more in b\n"},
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
			use := tc.args
			if tc.use != "" {
				use = tc.use
				if got, want := refused(t, strings.Fields(tc.args)...), ": for all modules of the workspace, run: golyze "+use; got != want {
					t.Errorf("golyze %s says %q, want %q", tc.args, got, want)
				}
			}
			if got, stdout, stderr := run(strings.Fields(use)...); got != tc.code || !strings.Contains(filepath.ToSlash(stdout), tc.out) {
				t.Errorf("golyze %s: exit %d, want %d with %q\n%s%s", use, got, tc.code, tc.out, stdout, stderr)
			}
		})
	}
	for _, args := range []string{"rule stats", "rule held staticcheck/SA4017", "rule sample staticcheck/SA4017"} {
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
	_, line, _ := strings.Cut(noModuleHere(errors.New("no workspace"), dir, flags).Error(), "golyze run ")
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

// go proposes `go mod init` there, which would make a second module beside the one that
// has the code. Each command that golyze names instead has to work as it is.
func TestCommandsAboveAModuleNameTheCommand(t *testing.T) {
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	files := map[string]string{
		".golyze.yaml": "rules:\n  govet/printf: error\n", "c.yaml": "rules:\n  govet/printf: warning\n", ".gitignore": "/build/\n", "loose.go": "package loose\n",
		"svc/go.mod": mod("svc"), "svc/a/a.go": "package a\n\nimport \"fmt\"\n\nfunc init() { fmt.Printf(\"%d\", \"x\") }\n", "svc/b/b.go": "package b\n",
		"web/go.mod": mod("web"), "web/index.js": "", "tools/go.mod": mod("tools"), "tools/t.go": "//go:build tools\n\npackage tools\n",
		"build/go.mod": mod("build"), "build/b.go": "package b\n", "node_modules/x/go.mod": mod("x"), "node_modules/x/x.go": "package x\n",
	}
	module(t, files)
	git(t, "init", "-q")
	commitAll(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	const fail, only = "govet/printf", " or above it, only below it: run: "
	for _, tc := range []struct {
		args string
		more map[string]string
		want string // after the directory
		out  string // of the command that it names
	}{
		{args: "run", want: only + "(cd 'svc' && golyze run)", out: fail},
		{args: "run ./...", want: only + "(cd 'svc' && golyze run)", out: fail},
		{args: "run .", want: only + "(cd 'svc' && golyze run)", out: fail},
		{args: "run work", want: only + "(cd 'svc' && golyze run)", out: fail},
		{args: "run loose.go", want: only + "(cd 'svc' && golyze run)", out: fail},
		{args: "run --new=HEAD", want: only + "(cd 'svc' && golyze run --new=HEAD)", out: "0 new since HEAD"},
		{args: "run svc", want: " or above it: run: (cd 'svc' && golyze run)", out: fail},
		{args: "run svc/a/a.go", want: " or above it: run: (cd 'svc' && golyze run ./a/a.go)", out: fail},
		{args: "run --config c.yaml svc/a", want: " or above it: run: (cd 'svc' && golyze run --config ../c.yaml ./a)", out: fail},
		{args: "run --new=HEAD svc/b loose.go", want: " or above it: run: (cd 'svc' && golyze run --new=HEAD ./b); in no module: loose.go", out: "0 new since HEAD"},
		{args: "baseline svc/a", want: " or above it: run: (cd 'svc' && golyze baseline ./a)", out: "no recorded violations"},
		{args: "baseline update --base=HEAD --config c.yaml svc", want: " or above it: run: (cd 'svc' && golyze baseline update --base=HEAD --config ../c.yaml)", out: "govet/printf: 1 more"},
		{args: "run", more: map[string]string{"api/go.mod": mod("api"), "api/a.go": "package api\n"}, want: only + "(cd 'api' && golyze run); (cd 'svc' && golyze run)"},
		{args: "run svc/b api", more: map[string]string{"api/go.mod": mod("api"), "api/a.go": "package api\n"}, want: " or above it: run: (cd 'svc' && golyze run ./b); (cd 'api' && golyze run)"},
		{args: "run", more: map[string]string{"a/go.mod": mod("a"), "a/a.go": "package a\n", "b/go.mod": mod("b"), "b/a.go": "package b\n", "c/go.mod": mod("c"), "c/a.go": "package c\n"}, want: only + "(cd 'a' && golyze run); (cd 'b' && golyze run); (cd 'c' && golyze run), and the same in the other modules below"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if put(t, tc.more); tc.more != nil {
				defer func() {
					for name := range tc.more {
						if err := os.RemoveAll(filepath.Dir(name)); err != nil {
							t.Error(err)
						}
					}
				}()
			}
			code, _, stderr := run(strings.Fields(tc.args)...)
			if want := "golyze: there is no go.mod in " + dir + tc.want + "\n"; code != 2 || !strings.HasPrefix(stderr, want) {
				t.Fatalf("exit %d\n%swant\n%s", code, stderr, want)
			}
			if tc.out == "" {
				return
			}
			_, use, _ := strings.Cut(tc.want, " && golyze ")
			use, _, _ = strings.Cut(use, ")")
			t.Chdir("svc")
			if _, stdout, stderr := run(strings.Fields(use)...); !strings.Contains(stdout, tc.out) {
				t.Errorf("golyze %s in svc: want %q\n%s%s", use, tc.out, stdout, stderr)
			}
		})
	}
	t.Run("no module", func(t *testing.T) {
		module(t, map[string]string{"loose.go": "package loose\n", "web/go.mod": mod("web")})
		for _, args := range [][]string{{"run"}, {"run", "loose.go"}} {
			if code, _, stderr := run(args...); code != 2 || strings.Contains(stderr, "below it") {
				t.Errorf("golyze %s: exit %d\n%s", strings.Join(args, " "), code, stderr)
			}
		}
	})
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
		{name: "another workspace", env: []string{"GOWORK=" + other}, want: escape.Command{}.Set("GOWORK", other).Raw() + " ", new: []string{"a/not.go", "b/c.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set(t, tc.env)
			code, _, stderr := run("run", "./...", "--new=main")
			_, line, _ := strings.Cut(strings.Split(stderr, "\n")[0], ", run: ")
			if want := tc.want + "golyze run --new=main"; code != 2 || line != want {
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
		"rule stats": ": run GOFLAGS=-tags=integration golyze rule stats in a module of the workspace, such as a\n",
	} {
		if code, _, stderr := run(strings.Fields(args)...); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("golyze %s: exit %d, want %q in\n%s", args, code, want, stderr)
		}
	}
}

func TestCommandsInNoModuleWithNothingToName(t *testing.T) {
	const mod = "module example.com/a\n\ngo 1.27\n"
	const no, record = "golyze: work matches no packages\n", "or above it: run this in the module that has the baseline\n"
	for name, tc := range map[string]struct{ files, says map[string]string }{
		"no workspace": {
			map[string]string{"a/go.mod": mod, "a/a.go": "package a\n"},
			map[string]string{"run": "only below it: run: (cd 'a' && golyze run)\n", "baseline": record, "baseline update": record, "rule stats": "or above it: run golyze rule stats in a module below it, such as a\n"},
		},
		"a workspace without code": {
			map[string]string{"go.work": workspaceOf("./a"), "a/go.mod": mod},
			map[string]string{"run": no, "baseline": no, "baseline update": no, "rule stats": "or above it\n"},
		},
	} {
		module(t, tc.files)
		for args, want := range tc.says {
			if code, stdout, stderr := run(strings.Fields(args)...); code != 2 || !strings.Contains(stderr, want) {
				t.Errorf("%s: golyze %s: exit %d, want %q in\n%s%s", name, args, code, want, stdout, stderr)
			}
		}
	}
}
