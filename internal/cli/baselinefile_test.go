package cli

import (
	"os"
	"strings"
	"testing"
)

// buildsRepo is changedRepo with Old in a file for Linux and in one for Windows, with
// violations for each argument.
func buildsRepo(t *testing.T, linux, windows []string) {
	t.Helper()
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": libHead, "lib/s_linux.go": relHead + remove("Old", linux...) + "\nvar _ = errors.New\n", "lib/s_windows.go": relHead + remove("Old", windows...) + "\nvar _ = errors.New\n"})
	commitAll(t)
}

// recordFor is golyze baseline update for each build in turn, with what the record has then.
func recordFor(t *testing.T, builds ...string) string {
	t.Helper()
	for _, goos := range builds {
		t.Setenv("GOOS", goos)
		succeed(t, "baseline", "update", "--base=HEAD")
	}
	return written(loadRecord(t).Violations)
}

// Two files that never build together can declare the same name (#1096).
func TestRecordOfOneNameInTwoBuilds(t *testing.T) {
	const linux, windows = "lib:Old@s_linux.go:govet/unusedresult 2\n", "lib:Old@s_windows.go:govet/unusedresult 1\n"
	buildsRepo(t, []string{"a", "b"}, []string{"c"})
	if got := recordFor(t, "linux", "windows"); got != linux+windows {
		t.Errorf("recorded\n%swant\n%s", got, linux+windows)
	}
	if err := os.RemoveAll(".golyze"); err != nil {
		t.Fatal(err)
	}
	if got := recordFor(t, "windows", "linux", "windows"); got != linux+windows {
		t.Errorf("recorded in another order\n%swant\n%s", got, linux+windows)
	}
	commitAll(t)

	t.Setenv("GOOS", "windows")
	put(t, map[string]string{"lib/s_windows.go": relHead + remove("Old", "c", "d")})
	wantRun(t, "one more for Windows", 1, "lib/s_windows.go:6 govet/unusedresult\nlib/s_windows.go:7 govet/unusedresult\n")

	put(t, map[string]string{"lib/s_windows.go": "package lib\n\nfunc Old() {}\n"})
	if got := recordFor(t, "windows", "linux"); got != linux {
		t.Errorf("fixed for Windows\n%swant\n%s", got, linux)
	}
	put(t, map[string]string{"lib/s_linux.go": "package lib\n\nfunc Old() {}\n"})
	if got := recordFor(t, "linux"); got != "" {
		t.Errorf("fixed for both\n%swant none", got)
	}
}

// Each file has its own function before and after a change, also when the text of one
// becomes that of the other.
func TestBaselineUpdateOfOneOfTwoBuilds(t *testing.T) {
	buildsRepo(t, []string{"a", "b"}, []string{"c"})
	recordFor(t, "linux", "windows")
	commitAll(t)
	put(t, map[string]string{"lib/s_linux.go": relHead + remove("Old", "c"), "lib/s_windows.go": relHead + remove("Old", "c", "d")})
	t.Setenv("GOOS", "linux")
	if code, stdout, stderr := run("baseline", "update", "--base=HEAD"); code != 0 {
		t.Errorf("linux: exit %d\n%s%s", code, stdout, stderr)
	}
	t.Setenv("GOOS", "windows")
	if code, stdout, stderr := run("baseline", "update", "--base=HEAD"); code != 1 || !strings.Contains(stdout, "lib/s_windows.go:7:") || strings.Contains(stdout, "lib/s_windows.go:6:") {
		t.Errorf("windows: exit %d\n%s%s", code, stdout, stderr)
	}
	const want = "lib:Old@s_linux.go:govet/unusedresult 1\nlib:Old@s_windows.go:govet/unusedresult 1\n"
	if got := written(loadRecord(t).Violations); got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
}

// A copy for another build is new code, also when the function that it is a copy of is in
// a file that the change edited too.
func TestBaselineUpdateRefusesACopyForAnotherBuild(t *testing.T) {
	changedRepo(t)
	const windows, linux = "lib/s_windows.go", "lib/s_linux.go"
	old := relHead + remove("Old", "a")
	put(t, map[string]string{"lib/lib.go": libHead, windows: old})
	recordFor(t, "windows")
	commitAll(t)
	put(t, map[string]string{windows: old + "\nvar X = 1\n", linux: old})
	const want = "lib:Old@s_windows.go:govet/unusedresult 1\n"
	if got := recordFor(t, "windows"); got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	t.Setenv("GOOS", "linux")
	code, stdout, stderr := run("baseline", "update", "--base=HEAD")
	if out := message.ReplaceAllString(stdout, "$1 $2"); code != 1 || !strings.HasPrefix(out, linux+":6 govet/unusedresult\n"+refusal) {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if got := written(loadRecord(t).Violations); got != want {
		t.Errorf("record for Linux\n%swant\n%s", got, want)
	}
}

// The entry follows a function to another file, and the run names what moves it.
func TestBaselineUpdateOfAFunctionInAnotherFile(t *testing.T) {
	const command = "GOOS=windows golyze baseline update"
	old := relHead + remove("Old", "a") + "\nfunc Other() {}\n"
	for name, tc := range map[string]struct {
		files   map[string]string
		refused string
	}{
		"moved": {
			map[string]string{"lib/s_windows.go": "package lib\n\nfunc Other() {}\n", "lib/t_windows.go": relHead + remove("Old", "a")}, "",
		},
		"the file has another name": {map[string]string{"lib/s_windows.go": "", "lib/t_windows.go": old}, ""},
		"moved with one more": {
			map[string]string{"lib/s_windows.go": "package lib\n\nfunc Other() {}\n", "lib/t_windows.go": relHead + remove("Old", "a", "b")}, "lib/t_windows.go:7 govet/unusedresult\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			t.Setenv("GOOS", "windows")
			put(t, map[string]string{"lib/lib.go": libHead, "lib/s_windows.go": old})
			record(t, 0, "recorded 1 finding in FILE\n")
			commitAll(t)
			git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			// Another change of the branch, which does not hide the command.
			put(t, map[string]string{"app/more.go": "package app\n\nfunc More() {}\n"})
			for file, text := range tc.files {
				if text != "" {
					put(t, map[string]string{file: text})
				} else if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			}
			commitAll(t)
			told := "lib/t_windows.go:6 govet/unusedresult\n\tOld is gone from lib/s_windows.go. If you renamed or moved it, run: " + command + "\n"
			wantRun(t, "before the update", 1, told+tc.refused+"1 recorded finding is gone; run: "+command+"\n")
			code, stdout, stderr := run("baseline", "update")
			refused := message.ReplaceAllString(stdout, "$1 $2")
			if tc.refused == "" && (code != 0 || stdout != lowered+"1 moved\n"+matches) || tc.refused != "" && (code != 1 || !strings.HasPrefix(refused, tc.refused)) {
				t.Errorf("golyze baseline update: exit %d\n%s%s", code, stdout, stderr)
			}
			const want = "lib:Old@t_windows.go:govet/unusedresult 1\n"
			if got := written(loadRecord(t).Violations); got != want {
				t.Errorf("record\n%swant\n%s", got, want)
			}
		})
	}
}

// What the commits of a release branch recorded follows a function too.
func TestBaselineUpdateKeepsWhatTheBranchCommittedInAnotherFile(t *testing.T) {
	const kept = "lib:Old@lib.go:govet/unusedresult 1\n"
	releaseRepo(t)
	git(t, "mv", "lib/release.go", "lib/next.go")
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != lowered+"1 more, 1 fewer\n"+matches {
		t.Errorf("exit %d\n%s%s", code, stdout, stderr)
	}
	if got, want := written(loadRecord(t).Violations), kept+"lib:Release@next.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	git(t, "checkout", "-q", "HEAD", ".golyze")
	put(t, map[string]string{"lib/next.go": relHead + remove("Release", "x", "y")})
	if code, stdout, stderr := run("baseline", "update"); code != 1 {
		t.Errorf("one more: exit %d\n%s%s", code, stdout, stderr)
	}
}

// An entry that names no file is from an older golyze. It allows nothing, and
// golyze baseline update writes the record again, also beside new code.
func TestRecordOfAnOlderGolyze(t *testing.T) {
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	buildsRepo(t, []string{"a", "b"}, []string{"c"})
	put(t, map[string]string{file: "\"lib:Old\": 2\n"})
	commitAll(t)
	put(t, map[string]string{"lib/new.go": relHead + remove("New", "d")})
	t.Setenv("GOOS", "windows")
	const added, command = "lib/new.go:6 govet/unusedresult\n", "GOOS=windows golyze baseline update"
	wantRun(t, "before the update", 1, added+"lib/s_windows.go:6 govet/unusedresult\n\tthe record has Old without its file, as an older golyze wrote it. Run: "+command+"\n"+
		"2 findings are recorded without a file, as an older golyze did; run: "+command+"\n")
	if code, stdout, stderr := run("baseline"); code != 0 || stdout != "no recorded violations\n" || stderr != "2 findings are recorded without a file, as an older golyze did; run: golyze baseline update\n" {
		t.Errorf("golyze baseline: exit %d\n%s%s", code, stdout, stderr)
	}
	// The number was that of all builds, so the others have to record theirs.
	const notChecked = "not checked: lib/s_linux.go (excluded by its build constraints)\n" + onOther + "linux"
	updates(t, 1, added+refusal+lowered+"1 fewer\n"+notChecked+again+refusedFindings(1), "lib:Old@s_windows.go:govet/unusedresult 1\n")
	if err := os.Remove("lib/new.go"); err != nil {
		t.Fatal(err)
	}
	if got, want := recordFor(t, "linux"), "lib:Old@s_linux.go:govet/unusedresult 2\nlib:Old@s_windows.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
}
