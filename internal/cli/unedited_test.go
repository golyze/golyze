package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

const (
	loads      = "package lib\n\nfunc Load() {}\n"
	deprecated = "package lib\n\n// Deprecated: gone.\nfunc Load() {}\n"
)

// placed is message for rules such as staticcheck/SA1019 too.
var placed = regexp.MustCompile(`(?m)(:\d+):\d+: .* \(([A-Za-z0-9/-]+)\)$`)

// loader is a file with a function that calls lib.Load, for each name.
func loader(pkg string, names ...string) string {
	src := "package " + pkg + "\n\nimport \"example.com/m/lib\"\n"
	for _, name := range names {
		src += "\nfunc " + name + "() { lib.Load() }\n"
	}
	return src
}

// branch makes a repository whose remote has files on its default branch the working
// directory.
func branch(t *testing.T, files map[string]string) {
	t.Helper()
	repository(t, files)
	git(t, "remote", "add", "origin", ".")
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "switch", "-q", "-c", "feature")
}

// unedited is the line about findings in code that the change did not edit.
func unedited(command string, places ...string) string {
	if len(places) == 1 {
		return fmt.Sprintf("1 finding is in code that this change did not edit (%s): fix it if you can; to accept it as an existing finding instead, run this and commit the files that it changes: %s\n", places[0], command)
	}
	return fmt.Sprintf("%d findings are in code that this change did not edit (%s): fix them if you can; to accept them as existing findings instead, run this and commit the files that it changes: %s\n", len(places), strings.Join(places, ", "), command)
}

// The line is there for the findings that golyze baseline update records, and only
// for those: whoever follows it is left with the others.
func TestRunNewNamesTheUpdateForCodeThatTheChangeDidNotEdit(t *testing.T) {
	const plain = "golyze baseline update"
	const sa = " staticcheck/SA1019\n"
	old := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.25\n", ".golyze.yaml": callerRules,
		"lib/lib.go": loads, "app/app.go": loader("app", "A", "B"),
	}
	deprecate := map[string]string{"lib/lib.go": deprecated}
	for _, tc := range []struct {
		name         string
		before       map[string]string
		commit       map[string]string // on the branch
		after        map[string]string
		args         []string
		noRemote     bool
		found, lines string // of the run
		left         string // of its findings, after the command
		command      string // the one that is named
		code         int    // of the command
	}{
		{
			name:  "a function that is deprecated now",
			after: deprecate,
			found: "app/app.go:5" + sa + "app/app.go:7" + sa, lines: unedited(plain, "app/app.go:5", "app/app.go:7"), command: plain,
		},
		{
			name:  "beside findings in code that the change wrote and edited",
			after: map[string]string{"lib/lib.go": deprecated, "app/new.go": loader("app", "New"), "app/app.go": strings.Replace(loader("app", "A", "B"), "B() { ", "B() { _ = 1; ", 1)},
			found: "app/app.go:5" + sa + "app/app.go:7" + sa + "app/new.go:5" + sa, lines: unedited(plain, "app/app.go:5"), command: plain,
			left: "app/app.go:7" + sa + "app/new.go:5" + sa, code: 1,
		},
		{
			name:   "only in code that the change wrote",
			before: deprecate,
			after:  map[string]string{"app/new.go": loader("app", "New")},
			found:  "app/new.go:5" + sa,
		},
		{
			name:  "a compile error",
			after: map[string]string{"lib/lib.go": "package lib\n"},
			found: "app/app.go:5 golyze/typecheck\napp/app.go:7 golyze/typecheck\n",
		},
		{
			name:   "code that the branch committed before",
			commit: map[string]string{"app/mine.go": loader("app", "Mine")},
			after:  deprecate, args: []string{"--new=HEAD"},
			found: "app/app.go:5" + sa + "app/app.go:7" + sa + "app/mine.go:5" + sa, lines: unedited(plain, "app/app.go:5", "app/app.go:7"), command: plain,
			left: "app/mine.go:5" + sa, code: 1,
		},
		{
			name:   "code that the branch renamed before",
			commit: map[string]string{"app/app.go": loader("app", "Mine", "B")},
			after:  deprecate, args: []string{"--new=HEAD"},
			found: "app/app.go:5" + sa + "app/app.go:7" + sa, lines: unedited(plain, "app/app.go:7"), command: plain,
			left: "app/app.go:5" + sa, code: 1,
		},
		{
			name:     "a branch without a remote",
			noRemote: true,
			commit:   map[string]string{"app/mine.go": loader("app", "Mine"), "lib/lib.go": deprecated}, args: []string{"--new=main"},
			found: "app/app.go:5" + sa + "app/app.go:7" + sa + "app/mine.go:5" + sa, lines: unedited(plain+" --base=main", "app/app.go:5", "app/app.go:7"), command: plain + " --base=main",
			left: "app/mine.go:5" + sa, code: 1,
		},
		{
			name:   "another configuration",
			before: map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "ci.yaml": callerRules},
			after:  deprecate, args: []string{"--new", "--config", "ci.yaml"},
			found: "app/app.go:5" + sa + "app/app.go:7" + sa, lines: unedited(plain+" --config ci.yaml", "app/app.go:5", "app/app.go:7"), command: plain + " --config ci.yaml",
		},
		{
			// The command writes nothing then.
			name:   "with a package that did not type-check",
			before: map[string]string{"bad/bad.go": loader("bad", "X") + "\nvar _ = missing\n"},
			after:  map[string]string{"lib/lib.go": deprecated, "bad/bad.go": strings.Replace(loader("bad", "X"), "{ ", "{ _ = 1; ", 1)},
			found:  "app/app.go:5" + sa + "app/app.go:7" + sa, lines: "not compared: bad (does not type-check at origin/main)\n",
		},
		{
			name:   "many places",
			before: map[string]string{"app/app.go": loader("app", "A", "B", "C", "D", "E")},
			after:  deprecate,
			found:  "app/app.go:5" + sa + "app/app.go:7" + sa + "app/app.go:9" + sa + "app/app.go:11" + sa + "app/app.go:13" + sa,
			lines:  strings.Replace(unedited(plain, "app/app.go:5", "app/app.go:7", "app/app.go:9", "2 more places"), "4 findings", "5 findings", 1), command: plain,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{}
			for _, more := range []map[string]string{old, tc.before} {
				maps.Copy(files, more)
			}
			if tc.noRemote {
				repository(t, files)
				git(t, "switch", "-q", "-c", "feature")
			} else {
				branch(t, files)
			}
			if tc.commit != nil {
				put(t, tc.commit)
				commitAll(t)
			}
			put(t, tc.after)
			args := tc.args
			if args == nil {
				args = []string{"--new"}
			}
			since := strings.TrimPrefix(args[0], "--new=")
			if since == "--new" {
				since = "origin/main"
			}
			findings := func(when string, code int, want string) string {
				t.Helper()
				got, stdout, stderr := run(append([]string{"run"}, args...)...)
				out := placed.ReplaceAllString(stdout, "$1 $2")
				if got != code || !strings.HasPrefix(out, want) {
					t.Errorf("%s: exit %d, want %d\n%swant\n%sstderr: %s", when, got, code, out, want, stderr)
				}
				return strings.TrimPrefix(out, want)
			}
			rest := findings("before", 1, tc.found+tc.lines)
			if tc.lines == "" && !strings.HasPrefix(rest, fmt.Sprintf("%d new since %s (", strings.Count(tc.found, "\n"), since)) {
				t.Errorf("after the findings: %s", rest)
			}
			if tc.command == "" {
				return
			}
			if code, stdout, stderr := run(strings.Fields(tc.command)[1:]...); code != tc.code {
				t.Fatalf("%s: exit %d, want %d\n%s%s", tc.command, code, tc.code, stdout, stderr)
			}
			rest = findings("after", tc.code, tc.left)
			if !strings.HasPrefix(rest, "recorded: ") || strings.Contains(rest, plain) {
				t.Errorf("after the command: %s", rest)
			}
		})
	}
}

func TestRunNewNamesTheUpdateInEachModule(t *testing.T) {
	branch(t, map[string]string{
		"go.work": "go 1.25\n\nuse (\n\t./a\n\t./b\n)\n", ".golyze.yaml": callerRules,
		"a/go.mod": "module example.com/m\n\ngo 1.25\n", "a/lib/lib.go": loads, "a/app/app.go": loader("app", "A"),
		"b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": loader("b", "B"),
	})
	put(t, map[string]string{"a/lib/lib.go": deprecated})
	const in = "(cd '%s' && golyze baseline update)"
	_, stdout, stderr := run("run", "--new", "./a/...", "./b/...")
	if want := unedited(fmt.Sprintf(in, "a"), "a/app/app.go:5") + unedited(fmt.Sprintf(in, "b"), "b/b.go:5"); !strings.Contains(stdout, want) {
		t.Errorf("got\n%swant\n%sstderr: %s", stdout, want, stderr)
	}
}

// Whoever reads the line in the log of CI can run the command on another system, where
// it would record nothing in a file that only the build of CI has.
func TestRunNewNamesTheUpdateForItsBuild(t *testing.T) {
	const update = "golyze baseline update"
	tagged := "//go:build e2e\n\n" + loader("app", "Tagged")
	for _, tc := range []struct {
		name          string
		env           map[string]string // of golyze run
		before        map[string]string
		args          []string
		noRemote      bool
		places        []string
		command       string
		alsoRaisedGo  bool
		withoutUpdate bool // the command is not run
	}{
		{
			name: "a file that every build has", env: map[string]string{"GOOS": "windows", "GOFLAGS": "-tags=e2e"},
			before: map[string]string{"app/app.go": loader("app", "A")},
			places: []string{"app/app.go:5"}, command: update,
		},
		{
			name: "a file of a system", env: map[string]string{"GOOS": "windows"},
			before: map[string]string{"app/app_windows.go": loader("app", "A"), "app/z.go": loader("app", "Z")},
			places: []string{"app/app_windows.go:5", "app/z.go:5"}, command: "GOOS=windows " + update,
		},
		{
			name: "a file of a build tag", env: map[string]string{"GOFLAGS": "-tags=e2e"},
			before: map[string]string{"app/e2e.go": tagged},
			places: []string{"app/e2e.go:7"}, command: "GOFLAGS=-tags=e2e " + update,
		},
		{
			name:   "a build tag of the configuration",
			before: map[string]string{"app/e2e.go": tagged, ".golyze.yaml": callerRules + "builds:\n  default:\n    tags: [e2e]\n"},
			places: []string{"app/e2e.go:7"}, command: update,
		},
		{
			name: "with a base and a configuration", env: map[string]string{"GOOS": "windows"}, noRemote: true,
			before: map[string]string{"app/app_windows.go": loader("app", "A"), ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "ci.yaml": callerRules},
			args:   []string{"--new=main", "--config", "ci.yaml"},
			places: []string{"app/app_windows.go:5"}, command: "GOOS=windows " + update + " --base=main --config ci.yaml",
		},
		{
			name: "in another module", env: map[string]string{"GOOS": "windows", "GOFLAGS": "-tags=e2e"},
			before: map[string]string{
				"ci.yaml": callerRules, ".golyze.yaml": dropped, "go.work": "go 1.25\n\nuse (\n\t.\n\t./b\n)\n", "b/go.mod": "module example.com/b\n\ngo 1.25\n", "b/b.go": "package b\n",
				"b/e2e_windows.go": strings.Replace(tagged, "package app", "package b", 1),
			},
			args:   []string{"--new", "--config", "ci.yaml", "./b/..."},
			places: []string{"b/e2e_windows.go:7"}, command: "(cd 'b' && GOOS=windows GOFLAGS=-tags=e2e " + update + " --config ../ci.yaml)", withoutUpdate: true,
		},
		{
			// The command that the line about the go line names leaves this out.
			name: "beside a raised go line", env: map[string]string{"GOOS": "windows"}, alsoRaisedGo: true,
			before: map[string]string{"go.mod": withGo("1.21"), "m.go": copies, ".golyze.yaml": callerRules + "  modernize/forvar: error\n", "app/app_windows.go": loader("app", "A")},
			places: []string{"app/app_windows.go:5"}, command: "GOOS=windows " + update,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"GOOS", "GOFLAGS"} {
				t.Setenv(name, "")
			}
			set := func(env map[string]string) {
				for name, value := range env {
					t.Setenv(name, value)
				}
			}
			unset := func() { set(map[string]string{"GOOS": "", "GOFLAGS": ""}) }
			files := map[string]string{"go.mod": withGo("1.25"), ".golyze.yaml": callerRules, "lib/lib.go": loads, "app/doc.go": "package app\n"}
			maps.Copy(files, tc.before)
			if tc.noRemote {
				repository(t, files)
				git(t, "switch", "-q", "-c", "feature")
			} else {
				branch(t, files)
			}
			change := map[string]string{"lib/lib.go": deprecated}
			if tc.alsoRaisedGo {
				change["go.mod"] = withGo("1.24")
			}
			put(t, change)
			if tc.noRemote {
				commitAll(t)
			}
			args := tc.args
			if args == nil {
				args = []string{"--new"}
			}
			args = append([]string{"run"}, args...)
			set(tc.env)
			code, stdout, stderr := run(args...)
			if want := unedited(tc.command, tc.places...); code != 1 || !strings.Contains(stdout, want) {
				t.Fatalf("exit %d\n%swant\n%sstderr: %s", code, stdout, want, stderr)
			}
			if tc.withoutUpdate {
				return
			}
			unset()
			words := strings.Fields(tc.command)
			for ; words[0] != "golyze"; words = words[1:] {
				name, value, _ := strings.Cut(words[0], "=")
				t.Setenv(name, value)
			}
			if code, stdout, stderr := run(words[1:]...); code != 0 {
				t.Fatalf("%s: exit %d\n%s%s", tc.command, code, stdout, stderr)
			}
			unset()
			set(tc.env)
			if code, stdout, stderr := run(args...); code != 0 {
				t.Errorf("after the command: exit %d\n%s%s", code, stdout, stderr)
			}
		})
	}
}

// The line about the raised go line names the command already.
func TestRunNewNamesTheUpdateOnceWithARaisedGoLine(t *testing.T) {
	branch(t, map[string]string{
		"go.mod": withGo("1.21"), ".golyze.yaml": "rules:\n  modernize/forvar: error\n  staticcheck/SA1019: error\n",
		"m.go": copies, "lib/lib.go": loads, "app/app.go": loader("app", "A"),
	})
	put(t, map[string]string{"go.mod": withGo("1.24"), "lib/lib.go": deprecated})
	_, stdout, stderr := run("run", "--new")
	const want = "golyze run fails on it until golyze baseline update records it\n" +
		"1 finding is in code that this change did not edit (app/app.go:5): fix it if you can; the same command records it too\n1 new since"
	if !strings.Contains(stdout, want) || strings.Count(stdout, "golyze baseline update") != 1 {
		t.Errorf("got\n%swant\n%sstderr: %s", stdout, want, stderr)
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Errorf("golyze baseline update: exit %d\n%s%s", code, stdout, stderr)
	}
	if code, stdout, stderr := run("run", "--new"); code != 0 {
		t.Errorf("after the update: exit %d\n%s%s", code, stdout, stderr)
	}
}

// So do the lines about a renamed function and a raised go line.
func TestRunNamesTheUpdateForItsBuild(t *testing.T) {
	const command, file = "GOOS=windows golyze baseline update", "lib/s_windows.go"
	// GOOS is still set, as the command does.
	follow := func(t *testing.T, args ...string) {
		t.Helper()
		if code, stdout, stderr := run("baseline", "update"); code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", command, code, stdout, stderr)
		}
		if code, stdout, stderr := run(append([]string{"run"}, args...)...); code != 0 || strings.Contains(stdout, "golyze baseline update") {
			t.Errorf("after the command: exit %d\n%s%s", code, stdout, stderr)
		}
	}
	t.Setenv("GOOS", "windows")
	t.Run("renamed", func(t *testing.T) {
		repository(t, map[string]string{"go.mod": withGo("1.25"), ".golyze.yaml": dropped, "lib/lib.go": "package lib\n", file: relHead + remove("Old", "a")})
		if code, stdout, stderr := run("baseline", "update"); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		put(t, map[string]string{file: relHead + remove("New", "a")})
		commitAll(t)
		code, stdout, stderr := run("run")
		if code != 1 || !strings.Contains(stdout, "\tOld is gone from lib/s_windows.go. If you renamed or moved it, run: "+command+"\n1 recorded finding is gone; run: "+command+"\n") {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		follow(t)
	})
	t.Run("raised go line", func(t *testing.T) {
		branch(t, map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": forVar, "m.go": "package m\n", "m_windows.go": copies})
		put(t, map[string]string{"go.mod": withGo("1.24")})
		code, stdout, stderr := run("run", "--new")
		if code != 0 || !strings.Contains(stdout, "; golyze run fails on it until "+command+" records it\n") {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		follow(t)
	})
}

// The command compares with HEAD then, and would record what the branch wrote.
func TestRunNewNamesNoUpdateInACherryPick(t *testing.T) {
	branch(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": callerRules, "lib/lib.go": loads, "app/app.go": loader("app", "A"),
	})
	put(t, map[string]string{"app/mine.go": loader("app", "Mine")})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": deprecated})
	if err := os.WriteFile(filepath.Join(".git", "CHERRY_PICK_HEAD"), []byte(strings.Repeat("0", 40)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run("run", "--new"); code != 1 || strings.Contains(stdout, "baseline update") {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
}

func TestRunNewUneditedJSON(t *testing.T) {
	branch(t, map[string]string{
		"go.mod": withGo("1.25"), ".golyze.yaml": callerRules, "lib/lib.go": loads, "app/app.go": loader("app", "A"),
	})
	put(t, map[string]string{"lib/lib.go": deprecated, "app/new.go": loader("app", "New")})
	_, stdout, stderr := run("run", "--new", "--format", "json")
	var got report.Changes
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: %q, stderr %q", err, stdout, stderr)
	}
	if len(got.Unedited) != 1 || got.Unedited[0].Command != "golyze baseline update" || len(got.Unedited[0].Findings) != 1 {
		t.Fatalf("got %s", stdout)
	}
	if at := got.Unedited[0].Findings[0]; filepath.Base(at.Filename) != "app.go" || at.Line != 5 || at.Column == 0 {
		t.Errorf("got %+v", at)
	}
	put(t, map[string]string{"lib/lib.go": loads})
	if _, stdout, _ := run("run", "--new", "--format", "json"); strings.Contains(stdout, "Unedited") {
		t.Errorf("without such a finding: %s", stdout)
	}
}
