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
