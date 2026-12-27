package cli

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const (
	libHead = "package lib\n\nimport \"errors\"\n\nfunc Load() { _ = errors.New }\n"
	// refusal is what follows a finding that golyze baseline update refuses.
	refusal = "\tnot recorded, since this change wrote the code\n\tnext: fix the code, or add a //golyze:ignore comment with a reason\n"
)

// remove is a function with a finding for each argument.
func remove(name string, args ...string) string {
	src := "\nfunc " + name + "() {\n"
	for _, a := range args {
		src += "\terrors.New(\"" + a + "\")\n"
	}
	return src + "}\n"
}

// updates runs golyze baseline update on a change since HEAD, and compares what it
// prints and the entries that it leaves.
func updates(t *testing.T, code int, want, entries string) {
	t.Helper()
	got, stdout, stderr := run("baseline", "update", "--base=HEAD")
	if out := message.ReplaceAllString(stdout, "$1 $2"); got != code || out != want {
		t.Errorf("exit %d, want %d\n%swant\n%sstderr: %s", got, code, out, want, stderr)
	}
	if got := written(loadRecord(t).Violations); got != entries {
		t.Errorf("record\n%swant\n%s", got, entries)
	}
}

func refusedFindings(n int) string {
	if n == 1 {
		return "golyze: fail: 1 finding was not recorded\n"
	}
	return fmt.Sprintf("golyze: fail: %d findings were not recorded\n", n)
}

// recordedRepo is changedRepo with the lib.go committed and recorded.
func recordedRepo(t *testing.T, code string, findings int) {
	t.Helper()
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": libHead + code})
	record(t, 0, "recorded "+count(findings, "finding")+" in FILE\n")
	commitAll(t)
}

// The room that a fix left in the baseline is not for what a later change adds.
func TestRunChangedReportsWhatAFixLeftRoomFor(t *testing.T) {
	recordedRepo(t, remove("Old", "a", "b"), 2)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a")})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a", "c")})
	wantRun(t, "within the allowance", 0, "0 findings (2 in the baseline not shown)\n")
	const added = "lib/lib.go:9 govet/unusedresult\n"
	wantSinceHead(t, 1, added+"1 new since HEAD (1 existing not shown)\n")
	updates(t, 1, added+refusal+lowered+"1 fewer\n"+refusedFindings(1), "lib:Old:govet/unusedresult 1\n")
}

func TestBaselineUpdateRefusesNewCode(t *testing.T) {
	for name, tc := range map[string]struct {
		was, now string
		recorded int
		new      string // the lines with new findings
		printed  string
		entries  string
	}{
		"one more in a function": {remove("Old", "a"), remove("Old", "a", "b"), 1, "9", "", "lib:Old:govet/unusedresult 1\n"},
		"a new function":         {remove("Old", "a"), remove("Old", "a") + remove("New", "a"), 1, "12", "", "lib:Old:govet/unusedresult 1\n"},
		// The same rule and message, and the line is another one.
		"one fixed and one added elsewhere": {remove("Old", "a") + remove("Two", "x", "b"), remove("Old") + remove("Two", "x", "b", "c"), 3, "13", lowered + "1 fewer\n", "lib:Two:govet/unusedresult 2\n"},
		"one replaced in the function":      {remove("Old", "a"), remove("Old", "b"), 1, "", "", "lib:Old:govet/unusedresult 1\n"},
		"a rename":                          {remove("Old", "a", "b"), remove("New", "a", "b"), 2, "", lowered + "2 moved\n", "lib:New:govet/unusedresult 2\n"},
		"a rename with one more":            {remove("Old", "a", "b"), remove("New", "a", "b", "c"), 2, "10", lowered + "2 moved\n", "lib:New:govet/unusedresult 2\n"},
		"a rename and a rewritten line":     {remove("Old", "a", "b", "c", "d"), remove("New", "a", "b", "c", "e"), 4, "11", lowered + "1 fewer\n", "lib:New:govet/unusedresult 3\n"},
		"a rename and a fix":                {remove("Old", "a", "b", "c"), remove("New", "a", "b"), 3, "", lowered + "1 fewer\n", "lib:New:govet/unusedresult 2\n"},
		"two names that move on": {
			remove("A", "a") + remove("B", "b", "c"), remove("B", "a") + remove("C", "b", "c"), 3, "", lowered + "2 more, 2 fewer\n",
			"lib:B:govet/unusedresult 1\nlib:C:govet/unusedresult 2\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			recordedRepo(t, tc.was, tc.recorded)
			put(t, map[string]string{"lib/lib.go": libHead + tc.now})
			found, printed, n := "", "", 0
			if tc.new != "" {
				found = "lib/lib.go:" + tc.new + " govet/unusedresult\n"
				printed, n = found+refusal, 1
			}
			last := matches
			if n > 0 {
				last = refusedFindings(n)
			}
			updates(t, n, printed+tc.printed+last, tc.entries)
			total := 0
			for _, m := range loadRecord(t).Violations {
				total += m
			}
			wantSinceHead(t, n, fmt.Sprintf("%s%d new since HEAD (%d existing not shown)\n", found, n, total))
			updates(t, n, printed+last, tc.entries)
			if n == 0 {
				wantRun(t, "updated", 0, fmt.Sprintf("0 findings (%d in the baseline not shown)\n", total))
			}
		})
	}
}

// An edit of the record by hand does not let new code pass.
func TestRunChangedReportsWhatIsRecordedByHand(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a", "b"), ".golyze/baseline/govet/unusedresult.yaml": "\"lib:Old\": 2\n"})
	const added, grown = "lib/lib.go:9 govet/unusedresult\n", "recorded: govet/unusedresult: 1 more existing finding\n"
	wantRun(t, "by hand", 0, "0 findings (2 in the baseline not shown)\n")
	wantSinceHead(t, 1, added+grown+"1 new since HEAD (1 existing not shown)\n")
	wantSinceHead(t, 0, grown+"0 new since HEAD (0 existing not shown)\n", "./app")
	if code, stdout, stderr := run("run", "--new=HEAD", "--format", "json"); code != 1 || !strings.Contains(stdout, `"Recorded":[{"Rule":"govet/unusedresult","Count":1}]`) {
		t.Errorf("json: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	updates(t, 1, added+refusal+lowered+"1 fewer\n"+refusedFindings(1), "lib:Old:govet/unusedresult 1\n")
	put(t, map[string]string{".golyze/baseline/govet/unusedresult.yaml": "x: 1\n"})
	if code, stdout, stderr := run("run", "--new=HEAD"); code != 2 || stdout != "" || !strings.Contains(stderr, "unusedresult.yaml: ") {
		t.Errorf("unreadable: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// Another package can have what makes a finding: the change did not write the code.
func TestBaselineUpdateRecordsWhatTheChangeCausedElsewhere(t *testing.T) {
	changedRepo(t)
	const dep, user = "package dep\n\nfunc Old() {}\n\nfunc New() {}\n", "package user\n\nimport \"example.com/m/dep\"\n\nfunc Use() { dep.Old() }\n"
	put(t, map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n", "dep/dep.go": dep, "user/user.go": user})
	commitAll(t)
	deprecated := strings.Replace(dep, "func Old", "// Old is old.\n//\n// Deprecated: use New.\nfunc Old", 1)
	put(t, map[string]string{"dep/dep.go": deprecated})
	const deprecation = ": SA1019: example.com/m/dep.Old is deprecated: use New. (staticcheck/SA1019)\n"
	const found = "user/user.go:5:14" + deprecation
	wantSinceHead(t, 1, found+"1 new since HEAD (0 existing not shown)\n")
	put(t, map[string]string{"user/more.go": "package user\n\nimport \"example.com/m/dep\"\n\nfunc More() { dep.Old() }\n"})
	const refused = "user/more.go:5:15" + deprecation
	updates(t, 1, refused+refusal+"staticcheck/SA1019: 1 more\n"+refusedFindings(1), "user:Use:staticcheck/SA1019 1\n")
	wantSinceHead(t, 1, refused+"recorded: staticcheck/SA1019: 1 more existing finding\n1 new since HEAD (1 existing not shown)\n")
}

func TestBaselineUpdateOfMovedCode(t *testing.T) {
	changedRepo(t)
	const (
		config = "rules:\n  govet/unusedresult: error\n  staticcheck/SA1019: error\n  unused/unused-object: error\n"
		initA  = "\nfunc init() {\n\terrors.New(\"a\")\n}\n"
		ioutil = "import _ \"io/ioutil\"\n"
	)
	put(t, map[string]string{
		".golyze.yaml": config, "lib/lib.go": libHead + remove("Exported", "a") + initA,
		"lib/util.go": "package lib\n\n" + ioutil, "lib/keep.go": "package lib\n", "lib/x_test.go": "package lib_test\n\nimport \"errors\"\n" + remove("helper", "a") + "\nvar _ = helper\n",
		"lib/unused.go": "package lib\n\nfunc unused() {\n\tprintln(1)\n\tprintln(2)\n}\n",
	})
	record(t, 0, "recorded 5 findings in FILE\n")
	if got, want := written(loadRecord(t).Violations), "lib [test]:helper:govet/unusedresult 1\nlib:@util.go:staticcheck/SA1019 1\nlib:Exported:govet/unusedresult 1\nlib:init@lib.go:govet/unusedresult 1\nlib:unused:unused/unused-object 1\n"; got != want {
		t.Fatalf("record\n%swant\n%s", got, want)
	}
	commitAll(t)
	// A function to another package, init and an import to other files, and a name
	// that is in the message of its finding.
	if err := os.Remove("lib/util.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{
		"lib/lib.go": "package lib\n\nfunc Load() {}\n", "app/moved.go": "package app\n\nimport \"errors\"\n" + remove("Exported", "a"),
		"lib/keep.go":   "package lib\n\nimport \"errors\"\n" + ioutil + initA,
		"lib/unused.go": "package lib\n\nfunc idle() {\n\tprintln(1)\n\tprintln(2)\n}\n",
	})
	const entries = "app:Exported:govet/unusedresult 1\nlib [test]:helper:govet/unusedresult 1\nlib:@keep.go:staticcheck/SA1019 1\nlib:idle:unused/unused-object 1\nlib:init@keep.go:govet/unusedresult 1\n"
	updates(t, 0, "govet/unusedresult: 2 moved\nstaticcheck/SA1019: 1 more, 1 fewer\nunused/unused-object: 1 moved\n"+matches, entries)
	wantRun(t, "moved", 0, "0 findings (5 in the baseline not shown)\n")
	wantSinceHead(t, 0, "0 new since HEAD (5 existing not shown)\n")
}

// The baseline moves with its module.
func TestRunChangedWithTheBaselineOfAMovedModule(t *testing.T) {
	changedRepo(t)
	svc := strings.Replace(removeA, "package m", "package svc", 1)
	put(t, map[string]string{"svc/go.mod": "module example.com/svc\n\ngo 1.25\n", "svc/a.go": svc, "svc/.golyze/baseline/govet/unusedresult.yaml": "\".:A\": 2\n"})
	commitAll(t)
	if err := os.Rename("svc", "moved"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("moved")
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	updates(t, 0, matches, ".:A:govet/unusedresult 2\n")
	put(t, map[string]string{"a.go": strings.Replace(svc, "\"b\")\n", "\"b\")\n\terrors.New(\"c\")\n", 1)})
	wantSinceHead(t, 1, "a.go:8 govet/unusedresult\n1 new since HEAD (2 existing not shown)\n")
}

// Which of two findings with the same text is new decides what is recorded.
func TestBaselineUpdateNextToAMovedFunction(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"lib/lib.go": libHead + remove("New", "a"), "lib/old.go": "package lib\n\nimport \"errors\"\n" + remove("Old", "a")})
	updates(t, 1, "lib/lib.go:8 govet/unusedresult\n"+refusal+refusedFindings(1), "lib:Old:govet/unusedresult 1\n")
}

// What golyze says of a comment of another tool follows the findings under it,
// and is recorded like any.
func TestBaselineUpdateWithACommentOfAnotherTool(t *testing.T) {
	const nolint = " //nolint:govet"
	with := func(src string) string { return strings.ReplaceAll(src, ")\n", ")"+nolint+"\n") }
	recordedRepo(t, with(remove("Old", "a")), 2)
	put(t, map[string]string{"lib/lib.go": libHead + with(remove("New", "a")+remove("Old", "a"))})
	const found = "lib/lib.go:8 govet/unusedresult\nlib/lib.go:8 golyze/foreign-suppression\n"
	wantSinceHead(t, 1, found+"2 new since HEAD (2 existing not shown)\n")
	const old = "lib:Old:golyze/foreign-suppression 1\nlib:Old:govet/unusedresult 1\n"
	updates(t, 1, strings.ReplaceAll(found, "\n", "\n"+refusal)+refusedFindings(2), old)
}

// golyze run names the command for a declaration that is gone, and what is gone from
// the ones that the change touched.
func TestRunNamesBaselineUpdate(t *testing.T) {
	recordedRepo(t, remove("Read", "a", "b")+remove("Other", "x"), 3)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Other", "x"), "app/moved.go": "package app\n\nimport \"errors\"\n" + remove("ReadAll", "a", "b")})
	const found = "app/moved.go:6 govet/unusedresult\n"
	hint := gone("Read", "lib")
	more := strings.Replace(found, ":6", ":7", 1)
	const left = "2 findings (1 in the baseline not shown)\n"
	const told = "2 recorded findings are gone; run: golyze baseline update\n"
	wantRun(t, "recorded by the branch", 1, found+hint+more+told+left)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	wantRun(t, "recorded before", 1, found+hint+more+told+left)
	wantRun(t, "a package", 1, found+hint+more, "./app")
	if _, stdout, _ := run("run", "--format", "json"); !strings.Contains(stdout, `"Note":"Read is gone from lib. `) || strings.Contains(stdout, "are gone") {
		t.Errorf("json: %s", stdout)
	}
	if _, stdout, stderr := run("run", "--fix"); strings.Contains(stdout+stderr, "baseline update") {
		t.Errorf("--fix: %s%s", stdout, stderr)
	}
	updates(t, 0, lowered+"2 moved\n"+matches, "app:ReadAll:govet/unusedresult 2\nlib:Other:govet/unusedresult 1\n")
	wantRun(t, "updated", 0, "0 findings (3 in the baseline not shown)\n")

	put(t, map[string]string{"lib/lib.go": libHead + remove("Other")})
	wantRun(t, "fixed", 0, "1 recorded finding is gone; run: golyze baseline update\n0 findings (2 in the baseline not shown)\n")
	wantSinceHead(t, 0, "1 recorded finding is gone; run: golyze baseline update\n0 new since HEAD (2 existing not shown)\n")
	// Of what an earlier change left, golyze says nothing.
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	wantRun(t, "fixed before", 0, "0 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{"lib/more.go": "package lib\n"})
	updates(t, 0, matches, "app:ReadAll:govet/unusedresult 2\nlib:Other:govet/unusedresult 1\n")
}

// gone is what golyze run prints below a finding when a declaration with recorded
// ones may have become another one.
func gone(old, from string) string {
	return "\t" + old + " is gone from " + from + ". If you renamed or moved it, run: golyze baseline update\n"
}

func TestRunNamesBaselineUpdateInAWorkspace(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{".golyze.yaml": dropped, "go.work": "go 1.25\n\nuse (\n\t./x\n\t\"./y's\"\n)\n",
		"x/go.mod": "module example.com/x\n\ngo 1.25\n", "x/x.go": "package x\n",
		"y's/go.mod": "module example.com/y\n\ngo 1.25\n", "y's/y.go": strings.Replace(removeA, "package m", "package y", 1)})
	if code, _, stderr := run("baseline", "update"); code != 2 || !strings.Contains(stderr, "there is no go.mod in ") {
		t.Errorf("above the modules: exit %d, stderr %q", code, stderr)
	}
	put(t, map[string]string{"y's/.golyze/baseline/govet/unusedresult.yaml": "\".:Z\": 2\n"})
	t.Chdir("x")
	_, stdout, _ := run("run", "../y's")
	if want := `run: (cd '../y'\''s' && golyze baseline update)` + "\n"; !strings.Contains(stdout, want) {
		t.Errorf("no %q in %q", want, stdout)
	}
}

// After a conflict in the record, that of the default branch and golyze baseline
// update give the one of the merged code, also while the merge is not committed.
func TestBaselineUpdateAfterAConflict(t *testing.T) {
	for _, how := range []string{"merge", "rebase"} {
		t.Run(how, func(t *testing.T) {
			recordedRepo(t, remove("One", "a")+"\nvar x = 1\n"+remove("Two", "b"), 2)
			git(t, "branch", "-f", "start")
			fix := func(branch, src string) {
				t.Helper()
				git(t, "switch", "-q", "-c", branch, "start")
				put(t, map[string]string{"lib/lib.go": libHead + src})
				if code, stdout, stderr := run("baseline", "update", "--base=start"); code != 0 {
					t.Fatalf("exit %d, %s%s", code, stdout, stderr)
				}
				commitAll(t)
			}
			fix("theirs", remove("One")+"\nvar x = 1\n"+remove("Two", "b"))
			git(t, "update-ref", "refs/remotes/origin/main", "theirs")
			fix("ours", remove("One", "a")+"\nvar x = 1\n"+remove("Two"))
			if err := gitFails(how, "origin/main"); err == nil {
				t.Fatal("no conflict")
			}
			side := "--theirs"
			if how == "rebase" {
				side = "--ours"
			}
			const file = ".golyze/baseline/govet/unusedresult.yaml"
			if err := gitFails("checkout", side, "--", file); err != nil {
				git(t, "checkout", "origin/main", "--", file) // removed on a side
			}
			if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != lowered+"no recorded violations left\n"+matches {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			wantRun(t, "merged", 0, "")
		})
	}
}

func gitFails(args ...string) error { return exec.Command("git", args...).Run() }
