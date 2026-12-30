package cli

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// namedUpdate matches a golyze baseline update in the text of a run, as a shell takes it.
var namedUpdate = regexp.MustCompile(`(?:\(cd '[^']*' && )?(?:[A-Z_]+=\S+ )*golyze baseline update(?: --base=[^\s)]+| --config [^\s)]+| --rules [^\s)]+| \./[^\s)]+)*\)?`)

func namedUpdates(stdout string) []string {
	var out []string
	for _, command := range namedUpdate.FindAllString(stdout, -1) {
		if !slices.Contains(out, command) {
			out = append(out, command)
		}
	}
	return out
}

// follow runs a command that golyze named, without the settings of the run that named it.
func follow(t *testing.T, command string) {
	t.Helper()
	top, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if in, rest, ok := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(command, "(cd '"), ")"), "' && "); ok {
		t.Chdir(in)
		defer t.Chdir(top)
		command = rest
	}
	env := map[string]string{"GOOS": "", "GOFLAGS": ""}
	words := strings.Fields(strings.ReplaceAll(command, "'", ""))
	for ; words[0] != "golyze"; words = words[1:] {
		name, value, _ := strings.Cut(words[0], "=")
		env[name] = value
	}
	for name, value := range env {
		defer t.Setenv(name, os.Getenv(name))
		t.Setenv(name, value)
	}
	if code, stdout, stderr := run(words[1:]...); code > 1 {
		t.Errorf("%s: exit %d\n%s%s", command, code, stdout, stderr)
	}
}

// recordFiles returns the files of all records below the working directory.
func recordFiles(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(filepath.ToSlash(path), ".golyze/baseline/") {
			out[path] = read(t, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// foundBy returns what a run reports, without what it says that the change did not edit.
func foundBy(t *testing.T, args ...string) []string {
	t.Helper()
	code, stdout, stderr := run(append([]string{"run", "--format", "json"}, args...)...)
	var got struct {
		report.Changes
		Issues []report.Issue
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("%v: exit %d: %v\n%s%s", args, code, err, stdout, stderr)
	}
	var out []string
	for _, is := range got.Issues {
		if !slices.ContainsFunc(got.Unedited, func(u report.Unedited) bool {
			return slices.Contains(u.Findings, report.Position{Filename: is.Pos.Filename, Line: is.Pos.Line, Column: is.Pos.Column})
		}) {
			out = append(out, fmt.Sprintf("%s %s:%d", is.Rule, filepath.Base(is.Pos.Filename), is.Pos.Line))
		}
	}
	return out
}

// orders returns the commands in each order.
func orders(commands []string) [][]string {
	if len(commands) < 2 {
		return [][]string{commands}
	}
	var out [][]string
	for i, first := range commands {
		for _, rest := range orders(slices.Delete(slices.Clone(commands), i, i+1)) {
			out = append(out, append([]string{first}, rest...))
		}
	}
	return out
}

// wantEnded runs golyze run with args, wants it to name these commands, and runs them as
// they are, in each order. No line may name a command after that, what the run reported as
// new may not be recorded, and the order may not matter.
func wantEnded(t *testing.T, args, want []string) (stdout string) {
	t.Helper()
	_, stdout, stderr := run(append([]string{"run"}, args...)...)
	if got := namedUpdates(stdout); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q\n%s%s", got, want, stdout, stderr)
	}
	var reported []string
	if slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "--new") }) {
		reported = foundBy(t, args...)
	}
	before := recordFiles(t)
	var first map[string]string
	for _, order := range orders(want) {
		for path := range recordFiles(t) {
			removed(t, path)
		}
		put(t, before)
		for _, command := range order {
			follow(t, command)
		}
		after := recordFiles(t)
		if _, stdout, stderr := run(append([]string{"run"}, args...)...); len(want) > 0 && len(namedUpdates(stdout)) > 0 {
			t.Errorf("after %q:\n%s%s", order, stdout, stderr)
		}
		all := foundBy(t, slices.DeleteFunc(slices.Clone(args), func(a string) bool { return strings.HasPrefix(a, "--new") })...)
		for _, is := range reported {
			if !slices.Contains(all, is) {
				t.Errorf("%q recorded %s, which the run reports as new", order, is)
			}
		}
		if first == nil {
			first = after
		} else if !maps.Equal(after, first) {
			t.Errorf("%q: got the record %q, want %q", order, after, first)
		}
	}
	return stdout
}

// onRemote makes the current commit that of a branch of the remote.
func onRemote(t *testing.T, name string) {
	t.Helper()
	git(t, "update-ref", "refs/remotes/origin/"+name, "HEAD")
}

func recordAll(t *testing.T) {
	t.Helper()
	if code, stdout, stderr := run("baseline", "update", "--base", "HEAD"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
}

func TestTheUpdatesThatGolyzeRunNamesEndTheLines(t *testing.T) {
	const update = "golyze baseline update"
	both := assignRule + "  modernize/any: error\n"
	base := map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": assignRule}
	with := func(files map[string]string) map[string]string {
		out := maps.Clone(base)
		maps.Copy(out, files)
		return out
	}
	// A release branch with code that main does not have, and a branch from it.
	release := func(t *testing.T) {
		repository(t, with(map[string]string{"m.go": "package m\n"}))
		git(t, "remote", "add", "origin", ".")
		onRemote(t, "main")
		git(t, "switch", "-q", "-c", "release")
		put(t, map[string]string{"r.go": "package m\n" + anyIn("R") + selfIn("S")})
		commitAll(t)
		recordAll(t)
		onRemote(t, "release")
		git(t, "switch", "-q", "-c", "pr", "origin/release")
	}
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T)
		args  []string
		want  []string
		lines []string // in the output
	}{
		{
			name: "a pull request into a release branch",
			setup: func(t *testing.T) {
				release(t)
				put(t, map[string]string{".golyze.yaml": both, "r.go": "package m\n" + anyIn("R") + selfIn("S2"), "n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
			},
			args: []string{"--new=origin/release"}, want: []string{update + " --base=origin/release"},
			lines: []string{checksMore + "1 finding", uncovered + "1 finding", "1 recorded finding is gone; run: "},
		},
		{
			name: "a pull request into a release branch, since the merge base",
			setup: func(t *testing.T) {
				release(t)
				put(t, map[string]string{".golyze.yaml": both})
				commitAll(t)
				git(t, "switch", "-q", "release")
				put(t, map[string]string{"later.go": "package m\n"})
				commitAll(t)
				onRemote(t, "release")
				git(t, "switch", "-q", "pr")
			},
			args: []string{"--new=MERGE_BASE"}, want: []string{update + " --base=MERGE_BASE"},
			lines: []string{checksMore + "1 finding"},
		},
		{
			name: "a change on a release branch that is not committed",
			setup: func(t *testing.T) {
				release(t)
				put(t, map[string]string{".golyze.yaml": both})
			},
			args: []string{"--new=origin/release"}, want: []string{update + " --base=origin/release"},
			lines: []string{checksMore + "1 finding"},
		},
		{
			name: "after a push to the default branch",
			setup: func(t *testing.T) {
				repository(t, with(map[string]string{"m.go": "package m\n" + selfIn("Old")}))
				recordAll(t)
				put(t, map[string]string{"m.go": "package m\n" + selfIn("New"), "n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
				git(t, "remote", "add", "origin", ".")
				onRemote(t, "main")
			},
			args: []string{"--new=HEAD~1"}, want: []string{update + " --base='HEAD~1'"},
			lines: []string{uncovered + "1 finding", "1 recorded finding is gone; run: "},
		},
		{
			name: "without a remote",
			setup: func(t *testing.T) {
				repository(t, with(map[string]string{"m.go": "package m\n" + anyIn("F") + selfIn("Gone")}))
				recordAll(t)
				put(t, map[string]string{".golyze.yaml": both, "m.go": "package m\n" + anyIn("F"), "n.go": "package m\n" + anyIn("Mine")})
				commitAll(t)
			},
			args: []string{"--new=HEAD~1"}, want: []string{update + " --base='HEAD~1'"},
			lines: []string{checksMore + "1 finding", "1 recorded finding is gone; run: "},
		},
		{
			name: "a branch behind the revision",
			setup: func(t *testing.T) {
				repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": callerRules + "  govet/assign: error\n", "lib/lib.go": loads, "app/app.go": loader("app", "A"), "m.go": "package m\n" + anyIn("F") + selfIn("Old")})
				recordAll(t)
				git(t, "switch", "-q", "-c", "feature")
				put(t, map[string]string{".golyze.yaml": callerRules + "  govet/assign: error\n  modernize/any: error\n", "lib/lib.go": deprecated, "m.go": "package m\n" + anyIn("F") + selfIn("New"), "n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
				git(t, "switch", "-q", "main")
				put(t, map[string]string{"other.go": "package m\n"})
				commitAll(t)
				git(t, "switch", "-q", "feature")
			},
			args: []string{"--new=main"}, want: []string{update + " --base=main"},
			lines: []string{checksMore + "1 finding", uncovered + "1 finding", "the same command records it too", "1 recorded finding is gone; run: "},
		},
		{
			name: "a branch behind the default branch",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + anyIn("F")}))
				put(t, map[string]string{".golyze.yaml": both})
				commitAll(t)
				git(t, "switch", "-q", "main")
				put(t, map[string]string{"other.go": "package m\n"})
				commitAll(t)
				onRemote(t, "main")
				git(t, "switch", "-q", "feature")
			},
			args: []string{"--new=origin/main"}, want: []string{update + " --base=origin/main"},
			lines: []string{checksMore + "1 finding"},
		},
		{
			name: "the default branch of the remote",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + anyIn("F") + selfIn("Old")}))
				recordAll(t)
				onRemote(t, "main")
				put(t, map[string]string{".golyze.yaml": both, "m.go": "package m\n" + anyIn("F") + selfIn("New"), "n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
			},
			args: []string{"--new"}, want: []string{update},
			lines: []string{checksMore + "1 finding", uncovered + "1 finding", "1 recorded finding is gone; run: "},
		},
		{
			// With --base=HEAD, the command would record Mine.
			name: "the last commit of a branch",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + anyIn("F")}))
				put(t, map[string]string{"n.go": "package m\n" + anyIn("Mine")})
				commitAll(t)
				put(t, map[string]string{".golyze.yaml": both})
			},
			args: []string{"--new=HEAD"}, want: []string{update},
			lines: []string{checksMore + canRefuse(1, inOld("2 findings", "modernize/any 2", update))},
		},
		{
			name: "only code of the branch, since its last commit",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n"}))
				put(t, map[string]string{"n.go": "package m\n" + anyIn("Mine")})
				commitAll(t)
				put(t, map[string]string{".golyze.yaml": both})
			},
			args:  []string{"--new=HEAD"},
			lines: []string{checksMore + inOld("1 finding", "modernize/any 1", "")},
		},
		{
			// The command refuses Mine and what the change adds to F, which main has.
			name: "a finding of the change, since the last commit of a branch",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n\nfunc F(x int) int { return x }\n" + selfIn("Gone") + anyIn("G")}))
				recordAll(t)
				onRemote(t, "main")
				put(t, map[string]string{"n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
				put(t, map[string]string{".golyze.yaml": both, "m.go": "package m\n\nfunc F(x int) int { x = x; return x }\n" + anyIn("G")})
			},
			args: []string{"--new=HEAD"}, want: []string{update},
			lines: []string{"m.go:", checksMore + inOld("1 finding", "modernize/any 1", update), "1 recorded finding is gone; run: "},
		},
		{
			name: "a new name, since the last commit of a branch",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + selfIn("F")}))
				recordAll(t)
				onRemote(t, "main")
				put(t, map[string]string{"n.go": "package m\n"})
				commitAll(t)
				put(t, map[string]string{"m.go": "package m\n" + selfIn("H")})
			},
			args: []string{"--new=HEAD"}, want: []string{update},
			lines: []string{uncovered + inOld("1 finding", "govet/assign 1", update), "1 recorded finding is gone; run: "},
		},
		{
			// Without --base, the command would record F, as the code of main has it.
			name: "what the branch fixed and the change brings back",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{".golyze.yaml": assignRule, "m.go": "package m\n" + selfIn("F") + anyIn("G")}))
				put(t, map[string]string{"m.go": "package m\n\nfunc F(x int) int { return x }\n" + anyIn("G")})
				commitAll(t)
				put(t, map[string]string{".golyze.yaml": both, "m.go": "package m\n" + selfIn("F") + anyIn("G")})
			},
			args:  []string{"--new=HEAD"},
			lines: []string{checksMore + inOld("1 finding", "modernize/any 1", "")},
		},
		{
			name: "a raised go line",
			setup: func(t *testing.T) {
				repository(t, map[string]string{"go.mod": withGo("1.21"), ".golyze.yaml": forVar, "m.go": copies})
				put(t, map[string]string{"go.mod": withGo("1.24")})
				commitAll(t)
			},
			args: []string{"--new=HEAD~1"}, want: []string{update + " --base='HEAD~1'"},
			lines: []string{"go.mod:3: go went from 1.21 to 1.24"},
		},
		{
			name: "a file that came into the build",
			setup: func(t *testing.T) {
				repository(t, with(map[string]string{"m.go": "package m\n", "i.go": "//go:build e2e\n\npackage m\n" + selfIn("F")}))
				put(t, map[string]string{"i.go": "package m\n" + selfIn("F"), "n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
			},
			args: []string{"--new=HEAD~1"}, want: []string{update + " --base='HEAD~1'"},
			lines: []string{"i.go came into the build"},
		},
		{
			name: "several modules",
			setup: func(t *testing.T) {
				files := map[string]string{"go.work": "go 1.27\n\nuse (\n\t./a\n\t./b\n)\n", ".golyze.yaml": assignRule}
				for _, m := range []string{"a", "b"} {
					files[m+"/go.mod"] = "module example.com/" + m + "\n\ngo 1.27\n"
					files[m+"/m.go"] = "package " + m + "\n" + anyIn("F") + selfIn("Old")
				}
				repository(t, files)
				for _, m := range []string{"a", "b"} {
					follow(t, "(cd '"+m+"' && "+update+" --base=HEAD)")
				}
				commitAll(t)
				put(t, map[string]string{
					".golyze.yaml": both, "a/n.go": "package a\n" + anyIn("Mine"),
					"a/m.go": "package a\n" + anyIn("F") + selfIn("New"), "b/m.go": "package b\n" + anyIn("F"),
				})
				commitAll(t)
			},
			args: []string{"--new=HEAD~1", "work"}, want: []string{"(cd 'a' && " + update + " --base='HEAD~1')", "(cd 'b' && " + update + " --base='HEAD~1')"},
			lines: []string{checksMore + "1 finding", uncovered + "1 finding", "1 recorded finding is gone; run: (cd 'a'", "1 recorded finding is gone; run: (cd 'b'"},
		},
		{
			name: "what is gone, without --new",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + selfIn("Gone")}))
				recordAll(t)
				onRemote(t, "main")
				put(t, map[string]string{"m.go": "package m\n"})
				commitAll(t)
			},
			want: []string{update}, lines: []string{"1 recorded finding is gone; run: "},
		},
		{
			name: "what is gone, since a commit that no Go file differs from",
			setup: func(t *testing.T) {
				release(t)
				put(t, map[string]string{"r.go": "package m\n"})
				commitAll(t)
				onRemote(t, "release")
			},
			args: []string{"--new=origin/release"}, want: []string{update + " --base=origin/release"},
			lines: []string{"1 recorded finding is gone; run: "},
		},
		{
			name: "what is gone with another configuration",
			setup: func(t *testing.T) {
				repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": "rules:\n  modernize/any: error\n", "ci.yaml": assignRule, "m.go": "package m\n" + selfIn("Gone")})
				follow(t, update+" --config ci.yaml")
				commitAll(t)
				put(t, map[string]string{"m.go": "package m\n" + anyIn("F")})
				commitAll(t)
			},
			args: []string{"--config", "ci.yaml"}, want: []string{update + " --config ci.yaml"},
		},
		{
			name: "what is gone from a file of another system",
			setup: func(t *testing.T) {
				repository(t, with(map[string]string{"m.go": "package m\n", "x_windows.go": "package m\n" + selfIn("Gone")}))
				t.Setenv("GOOS", "windows")
				recordAll(t)
				put(t, map[string]string{"x_windows.go": "package m\n\nfunc Gone(x int) int { return x }\n"})
			},
			want: []string{"GOOS=windows " + update}, lines: []string{"1 recorded finding is gone; run: "},
		},
		{
			// The command compares with HEAD then, and would record Mine.
			name: "during a cherry-pick",
			setup: func(t *testing.T) {
				branch(t, with(map[string]string{"m.go": "package m\n" + anyIn("F") + selfIn("Old")}))
				recordAll(t)
				onRemote(t, "main")
				put(t, map[string]string{"n.go": "package m\n" + selfIn("Mine")})
				commitAll(t)
				put(t, map[string]string{".golyze.yaml": both, "m.go": "package m\n" + anyIn("F")})
				if err := os.WriteFile(filepath.Join(".git", "CHERRY_PICK_HEAD"), []byte(strings.Repeat("0", 40)+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			args:  []string{"--new"},
			lines: []string{checksMore + inOld("1 finding", "modernize/any 1", "")},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOOS", "")
			t.Setenv("GOFLAGS", "")
			tc.setup(t)
			if slices.Contains(tc.args, "--new=MERGE_BASE") {
				out, err := exec.Command("git", "merge-base", "origin/release", "HEAD").Output()
				if err != nil {
					t.Fatal(err)
				}
				for _, words := range [][]string{tc.args, tc.want} {
					words[0] = strings.Replace(words[0], "MERGE_BASE", strings.TrimSpace(string(out)), 1)
				}
			}
			stdout := wantEnded(t, tc.args, tc.want)
			for _, line := range tc.lines {
				if !strings.Contains(stdout, line) {
					t.Errorf("got\n%swant %q", stdout, line)
				}
			}
		})
	}
}

func TestRunNamesTheUpdateAfterFixingWhatIsRecorded(t *testing.T) {
	const command = "GOOS=windows golyze baseline update --config ci.yaml --rules modernize/any './...'"
	t.Setenv("GOOS", "windows")
	repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": assignRule, "ci.yaml": anyRule, "m.go": "package m\n", "x_windows.go": "package m\n" + anyIn("F")})
	follow(t, "GOOS=windows golyze baseline update --config ci.yaml")
	commitAll(t)
	if len(recordFiles(t)) != 1 {
		t.Fatal("nothing recorded")
	}
	code, stdout, stderr := run("run", "--fix", "--recorded", "--config", "ci.yaml", "--rules", "modernize/any", "./...")
	if code != 0 || !strings.Contains(stdout, "run: "+command+"\n") {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	follow(t, command)
	if left := recordFiles(t); len(left) > 0 {
		t.Errorf("after the command: %q", left)
	}
}

// Without --base, the command would take the numbers of the branch, and record what the
// branch wrote.
func TestRunNewNamesTheBaseThatResolvesAConflict(t *testing.T) {
	repository(t, map[string]string{"go.mod": goMod, ".golyze.yaml": assignRule, "m.go": "package m\n" + selfIn("F"), "n.go": "package m\n" + selfIn("G")})
	recordAll(t)
	git(t, "switch", "-q", "-c", "feature")
	put(t, map[string]string{"m.go": "package m\n" + selfIn("F2"), "mine.go": "package m\n" + selfIn("Mine")})
	if code, stdout, stderr := run("baseline", "update", "--base=main"); code != 1 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
	git(t, "switch", "-q", "main")
	put(t, map[string]string{"n.go": "package m\n" + selfIn("G2")})
	recordAll(t)
	git(t, "switch", "-q", "feature")
	if err := gitFails("merge", "main"); err == nil {
		t.Fatal("no conflict")
	}
	_, stdout, stderr := run("run", "--new=main")
	const command = "golyze baseline update --base=main"
	if !strings.Contains(stderr, ": run "+command+" in its module") {
		t.Fatalf("got\n%s%s", stdout, stderr)
	}
	follow(t, command)
	if got, want := foundBy(t), []string{"govet/assign mine.go:4"}; !slices.Equal(got, want) {
		t.Errorf("golyze run: got %q, want %q", got, want)
	}
	if got := foundBy(t, "--new=main"); len(got) != 1 {
		t.Errorf("golyze run --new=main: got %q", got)
	}
}
