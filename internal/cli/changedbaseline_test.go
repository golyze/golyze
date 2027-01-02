package cli

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	libHead = "package lib\n\nimport \"errors\"\n\nfunc Load() { _ = errors.New }\n"
	// refusal is what follows a finding that golyze baseline update --base=HEAD refuses.
	refusal = "\tnot recorded, since the code is new or edited since HEAD\n\tnext: fix the code, or add a //golyze:ignore comment with a reason\n"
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
	wantUpdated(t, code, want, entries, "--base=HEAD")
}

// wantUpdated compares what golyze baseline update prints and the entries that it leaves.
func wantUpdated(t *testing.T, code int, want, entries string, args ...string) {
	t.Helper()
	wantOutput(t, places, code, want, append([]string{"baseline", "update"}, args...)...)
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
	updates(t, 1, added+refusal+lowered+"1 fewer\n"+refusedFindings(1), "lib:Old@lib.go:govet/unusedresult 1\n")
}

func TestBaselineUpdateRefusesNewCode(t *testing.T) {
	for name, tc := range map[string]struct {
		was, now string
		recorded int
		new      string // the lines with new findings
		printed  string
		entries  string
	}{
		"one more in a function": {remove("Old", "a"), remove("Old", "a", "b"), 1, "9", "", "lib:Old@lib.go:govet/unusedresult 1\n"},
		"a new function":         {remove("Old", "a"), remove("Old", "a") + remove("New", "a"), 1, "12", "", "lib:Old@lib.go:govet/unusedresult 1\n"},
		// The same rule and message, and the line is another one.
		"one fixed and one added elsewhere": {remove("Old", "a") + remove("Two", "x", "b"), remove("Old") + remove("Two", "x", "b", "c"), 3, "13", lowered + "1 fewer\n", "lib:Two@lib.go:govet/unusedresult 2\n"},
		"one replaced in the function":      {remove("Old", "a"), remove("Old", "b"), 1, "", "", "lib:Old@lib.go:govet/unusedresult 1\n"},
		"a rename":                          {remove("Old", "a", "b"), remove("New", "a", "b"), 2, "", lowered + "2 moved\n", "lib:New@lib.go:govet/unusedresult 2\n"},
		"a rename with one more":            {remove("Old", "a", "b"), remove("New", "a", "b", "c"), 2, "10", lowered + "2 moved\n", "lib:New@lib.go:govet/unusedresult 2\n"},
		"a rename and a rewritten line":     {remove("Old", "a", "b", "c", "d"), remove("New", "a", "b", "c", "e"), 4, "11", lowered + "1 fewer\n", "lib:New@lib.go:govet/unusedresult 3\n"},
		"a rename and a fix":                {remove("Old", "a", "b", "c"), remove("New", "a", "b"), 3, "", lowered + "1 fewer\n", "lib:New@lib.go:govet/unusedresult 2\n"},
		"two names that move on": {
			remove("A", "a") + remove("B", "b", "c"), remove("B", "a") + remove("C", "b", "c"), 3, "", lowered + "2 more, 2 fewer\n",
			"lib:B@lib.go:govet/unusedresult 1\nlib:C@lib.go:govet/unusedresult 2\n",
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
		})
	}
}

// An edit of the record by hand does not let new code pass.
func TestRunChangedReportsWhatIsRecordedByHand(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a", "b"), ".golyze/baseline/govet/unusedresult.yaml": "\"lib:Old@lib.go\": 2\n"})
	const added, grown = "lib/lib.go:9 govet/unusedresult\n", "recorded: govet/unusedresult: 1 more existing finding\n"
	wantRun(t, "by hand", 0, "0 findings (2 in the baseline not shown)\n")
	wantSinceHead(t, 1, added+grown+"1 new since HEAD (1 existing not shown)\n")
	wantSinceHead(t, 0, grown+"0 new since HEAD (0 existing not shown)\n", "./app")
	if code, stdout, stderr := run("run", "--new=HEAD", "--format", "json"); code != 1 || !strings.Contains(stdout, `"Recorded":[{"Rule":"govet/unusedresult","Count":1}]`) {
		t.Errorf("json: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	updates(t, 1, added+refusal+lowered+"1 taken out that was not committed\n"+refusedFindings(1), "lib:Old@lib.go:govet/unusedresult 1\n")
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
	wantSinceHead(t, 1, found+unedited("", "user/user.go:5")+"1 new since HEAD (0 existing not shown)\n")
	put(t, map[string]string{"user/more.go": "package user\n\nimport \"example.com/m/dep\"\n\nfunc More() { dep.Old() }\n"})
	const refused = "user/more.go:5:15" + deprecation
	updates(t, 1, refused+refusal+"staticcheck/SA1019: 1 more\n"+refusedFindings(1), "user:Use@user.go:staticcheck/SA1019 1\n")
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
	if got, want := written(loadRecord(t).Violations), "lib [test]:helper@x_test.go:govet/unusedresult 1\nlib:@util.go:staticcheck/SA1019 1\nlib:Exported@lib.go:govet/unusedresult 1\nlib:init@lib.go:govet/unusedresult 1\nlib:unused@unused.go:unused/unused-object 1\n"; got != want {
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
	const entries = "app:Exported@moved.go:govet/unusedresult 1\nlib [test]:helper@x_test.go:govet/unusedresult 1\nlib:@keep.go:staticcheck/SA1019 1\nlib:idle@unused.go:unused/unused-object 1\nlib:init@keep.go:govet/unusedresult 1\n"
	updates(t, 0, "govet/unusedresult: 2 moved\nstaticcheck/SA1019: 1 more, 1 fewer\nunused/unused-object: 1 moved\n"+matches, entries)
	wantRun(t, "moved", 0, "0 findings (5 in the baseline not shown)\n")
	wantSinceHead(t, 0, "0 new since HEAD (5 existing not shown)\n")
}

// An entry that stayed would allow a new finding later.
func TestBaselineUpdateOfMovedCodeThroughALink(t *testing.T) {
	for name, tc := range map[string]struct {
		links map[string]string
		dir   string
		work  string
	}{
		"to a module":                            {map[string]string{"../linked": "work/svc"}, "../linked", ""},
		"that go.work names, below another link": {map[string]string{"linked": "svc", "../up": "work"}, "../up/linked", "go 1.25\n\nuse ./linked\n"},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"svc/go.mod": "module example.com/svc\n\ngo 1.25\n", "svc/a.go": "package svc\n\nimport \"errors\"\n" + remove("Old", "a")})
			if tc.work != "" {
				put(t, map[string]string{"go.work": tc.work})
			}
			link(t, tc.links)
			t.Chdir(filepath.Join(workingDir(t), tc.dir)) // absolute, so that the link stays in its name
			record(t, 0, "recorded 1 finding in FILE\n")
			commitAll(t)
			if err := os.Rename("a.go", "b.go"); err != nil {
				t.Fatal(err)
			}
			updates(t, 0, "govet/unusedresult: 1 moved\n"+matches, ".:Old@b.go:govet/unusedresult 1\n")
			commitAll(t)
			edit(t, "b.go", "Old", "New")
			updates(t, 0, "govet/unusedresult: 1 moved\n"+matches, ".:New@b.go:govet/unusedresult 1\n")
		})
	}
}

// The name of a method has its receiver, which can become a pointer.
func TestMethodWithAnotherReceiver(t *testing.T) {
	changedRepo(t)
	const src = "package lib\n\nimport \"errors\"\n\nfunc Load() {}\n\ntype T struct{}\n\nfunc (t T) M(v int) { errors.New(\"a\") }\n\nfunc (t T) Other(v int) { errors.New(\"a\") }\n"
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "lib/lib.go": src})
	record(t, 0, "recorded 2 findings in FILE\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, "(t T) M(v int) {", "(t *T) M(w string) {", 1)})
	left := uncovered + inOldElsewhere("1 finding", "govet/unusedresult 1")
	wantSinceHead(t, 0, left+"0 new since HEAD (2 existing not shown)\n")
	updates(t, 0, "govet/unusedresult: 1 moved\n"+matches, "lib:(*T).M@lib.go:govet/unusedresult 1\nlib:(T).Other@lib.go:govet/unusedresult 1\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(src, "\"a\") }\n\n", "\"a\"); errors.New(\"a\") }\n\n", 1)})
	wantSinceHead(t, 1, "lib/lib.go:9 govet/unusedresult\n"+left+"1 new since HEAD (2 existing not shown)\n")
}

// The baseline moves with its module.
func TestRunChangedWithTheBaselineOfAMovedModule(t *testing.T) {
	changedRepo(t)
	svc := strings.Replace(removeA, "package m", "package svc", 1)
	put(t, map[string]string{"svc/go.mod": "module example.com/svc\n\ngo 1.25\n", "svc/a.go": svc, "svc/.golyze/baseline/govet/unusedresult.yaml": "\".:A@a.go\": 2\n"})
	commitAll(t)
	if err := os.Rename("svc", "moved"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("moved")
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	updates(t, 0, matches, ".:A@a.go:govet/unusedresult 2\n")
	put(t, map[string]string{"a.go": strings.Replace(svc, "\"b\")\n", "\"b\")\n\terrors.New(\"c\")\n", 1)})
	wantSinceHead(t, 1, "a.go:8 govet/unusedresult\n1 new since HEAD (2 existing not shown)\n")
}

// Which of two findings with the same text is new decides what is recorded.
func TestBaselineUpdateNextToAMovedFunction(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"lib/lib.go": libHead + remove("New", "a"), "lib/old.go": "package lib\n\nimport \"errors\"\n" + remove("Old", "a")})
	updates(t, 1, "lib/lib.go:8 govet/unusedresult\n"+refusal+"govet/unusedresult: 1 moved\n"+refusedFindings(1), "lib:Old@old.go:govet/unusedresult 1\n")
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
	const old = "lib:Old@lib.go:golyze/foreign-suppression 1\nlib:Old@lib.go:govet/unusedresult 1\n"
	updates(t, 1, strings.ReplaceAll(found, "\n", "\n"+refusal)+refusedFindings(2), old)
}

// A comment at the end of a line in a group counts for the name on that line.
func TestBaselineOfACommentInAGroup(t *testing.T) {
	const (
		nolint = " //nolint:gosec\n"
		group  = "package lib\n\nfunc Load() {}\n\nconst (\n\tUser     = \"u\"\n\tPassword = \"p\"" + nolint + "\tToken    = \"t\"\n)\n"
		entry  = "lib:Password@lib.go:golyze/foreign-suppression 1\n"
	)
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": group})
	record(t, 0, "recorded 1 finding in FILE\n")
	commitAll(t)

	put(t, map[string]string{"lib/lib.go": strings.Replace(group, "\tUser ", "\tHost     = \"h\"\n\tUser ", 1)})
	wantRun(t, "a name above", 0, "0 findings (1 in the baseline not shown)\n")
	updates(t, 0, matches, entry)

	// The comment that is gone makes no room for one on another line.
	put(t, map[string]string{"lib/lib.go": strings.Replace(strings.Replace(group, nolint, "\n", 1), "\"t\"\n", "\"t\""+nolint, 1)})
	const added = "lib/lib.go:8 golyze/foreign-suppression\n"
	const told = "1 recorded finding is gone; run: golyze baseline update\n"
	wantRun(t, "on another line", 1, added+told)
	wantSinceHead(t, 1, added+"1 new since HEAD (0 existing not shown)\n")

	// A record of when it counted for the first name of the group.
	put(t, map[string]string{"lib/lib.go": group, ".golyze/baseline/golyze/foreign-suppression.yaml": "\"lib:User@lib.go\": 1\n"})
	commitAll(t)
	updates(t, 0, "golyze/foreign-suppression: 1 more, 1 fewer\n"+matches, entry)
}

// golyze run names the command for a declaration that is gone, and what is gone from
// the ones that the change touched.
func TestRunNamesBaselineUpdate(t *testing.T) {
	recordedRepo(t, remove("Read", "a", "b")+remove("Other", "x"), 3)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Other", "x"), "app/moved.go": "package app\n\nimport \"errors\"\n" + remove("ReadAll", "a", "b")})
	const found = "app/moved.go:6 govet/unusedresult\n"
	hint := gone("Read", "lib/lib.go")
	more := strings.Replace(found, ":6", ":7", 1)
	const left = "2 findings (1 in the baseline not shown)\n"
	const told = "2 recorded findings are gone; run: golyze baseline update\n"
	wantRun(t, "recorded by the branch", 1, found+hint+more+told+left)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	wantRun(t, "recorded before", 1, found+hint+more+told+left)
	wantRun(t, "a package", 1, found+gone("Read", "lib/lib.go", "./app")+more, "./app")
	if _, stdout, _ := run("run", "--format", "json"); !strings.Contains(stdout, `"Note":"Read is gone from lib/lib.go. `) || strings.Contains(stdout, "are gone") {
		t.Errorf("json: %s", stdout)
	}
	if _, stdout, stderr := run("run", "--fix"); strings.Contains(stdout+stderr, "baseline update") {
		t.Errorf("--fix: %s%s", stdout, stderr)
	}
	updates(t, 0, lowered+"2 moved\n"+matches, "app:ReadAll@moved.go:govet/unusedresult 2\nlib:Other@lib.go:govet/unusedresult 1\n")
	wantRun(t, "updated", 0, "0 findings (3 in the baseline not shown)\n")

	put(t, map[string]string{"lib/lib.go": libHead + remove("Other")})
	wantRun(t, "fixed", 0, "1 recorded finding is gone; run: golyze baseline update\n0 findings (2 in the baseline not shown)\n")
	wantSinceHead(t, 0, "1 recorded finding is gone; run: golyze baseline update\n0 new since HEAD (2 existing not shown)\n")
	// What an earlier change left can be taken out where no Go file is changed.
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	wantRun(t, "fixed before", 0, "1 recorded finding is gone; run: golyze baseline update\n0 findings (2 in the baseline not shown)\n")
	put(t, map[string]string{"lib/more.go": "package lib\n"})
	const kept = "app:ReadAll@moved.go:govet/unusedresult 2\nlib:Other@lib.go:govet/unusedresult 1\n"
	const other = "golyze: pass: recorded what the change did; 1 recorded finding is gone from other code\n"
	wantRun(t, "fixed before, on a branch", 0, "0 findings (2 in the baseline not shown)\n")
	updates(t, 0, other, kept)
	// No Go file is changed since HEAD, but the branch has a change.
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != other {
		t.Errorf("on a branch: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	// The rest of a rule that is off is not known.
	put(t, map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: off\n"})
	updates(t, 0, matches, kept)
	git(t, "checkout", "-q", ".golyze.yaml")
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	updates(t, 0, lowered+"1 fewer\n"+matches, "app:ReadAll@moved.go:govet/unusedresult 2\n")
	wantRun(t, "taken out", 0, "0 findings (2 in the baseline not shown)\n")
}

// gone is what golyze run prints below a finding when a declaration with recorded
// ones may have become another one, in a run of targets.
func gone(old, from string, targets ...string) string {
	return "\t" + old + " is gone from " + from + ". If you renamed or moved it, run: " + strings.Join(append([]string{"golyze baseline update"}, targets...), " ") + "\n"
}

func TestRunNamesBaselineUpdateInAWorkspace(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{".golyze.yaml": dropped, "go.work": "go 1.25\n\nuse (\n\t./x\n\t\"./y's\"\n)\n",
		"x/go.mod": "module example.com/x\n\ngo 1.25\n", "x/x.go": "package x\n",
		"y's/go.mod": "module example.com/y\n\ngo 1.25\n", "y's/y.go": strings.Replace(removeA, "package m", "package y", 1)})
	if code, _, stderr := run("baseline", "update"); code != 2 || !strings.Contains(stderr, "git finds no working tree here") {
		t.Errorf("above the modules: exit %d, stderr %q", code, stderr)
	}
	put(t, map[string]string{"y's/.golyze/baseline/govet/unusedresult.yaml": "\".:Z@y.go\": 2\n"})
	t.Chdir("x")
	_, stdout, _ := run("run", "../y's")
	if want := `run: (cd '../y'\''s' && golyze baseline update .)` + "\n"; !strings.Contains(stdout, want) {
		t.Errorf("no %q in %q", want, stdout)
	}
}

// golyze baseline update resolves a conflict in the record, whichever side was taken
// before, also while the merge is not committed.
func TestBaselineUpdateAfterAConflict(t *testing.T) {
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	conflict := func(t *testing.T, how string) {
		t.Helper()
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
	}
	const next = "next: git add '" + file + "'\n"
	// --theirs is the record of origin/main in a merge, and that of the branch in a rebase.
	for _, tc := range []struct{ how, side string }{{"merge", ""}, {"merge", "--theirs"}, {"rebase", ""}, {"rebase", "--theirs"}} {
		t.Run(tc.how+tc.side, func(t *testing.T) {
			conflict(t, tc.how)
			if tc.side != "" {
				git(t, "checkout", tc.side, "--", file)
			}
			code, stdout, stderr := run("baseline", "update")
			if code != 0 || !strings.HasPrefix(stdout, lowered+"no recorded violations left\n") || !strings.HasSuffix(stdout, " (origin/main), and applied what the change did\n"+next+matches) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if err := gitFails("diff", "--quiet", "--diff-filter=U"); err == nil {
				t.Error("the index was written")
			}
			git(t, "add", file)
			wantRun(t, "merged", 0, "")
			if code, stdout, _ := run("baseline", "update"); code != 0 || stdout != matches {
				t.Errorf("again: exit %d, stdout %q", code, stdout)
			}
		})
	}
	t.Run("nothing written", func(t *testing.T) {
		conflict(t, "merge")
		before := tree(t)
		fails := func(want string, args ...string) {
			t.Helper()
			code, stdout, stderr := run(args...)
			if code != 2 || stdout != "" || !strings.Contains(stderr, want) || !maps.Equal(tree(t), before) {
				t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
			}
		}
		const hint = "run golyze baseline update in its module without paths or --rules, which resolves it"
		fails(hint, "run")
		fails(hint, "baseline", "update", "./...")
		git(t, "update-ref", "-d", "refs/remotes/origin/main")
		before = tree(t)
		fails("cannot resolve the conflict without the record from before the change", "baseline", "update")
	})
}

// One side fixed the last violations of a rule, which removes its file, and the other
// one changed it.
func TestBaselineUpdateAfterAConflictWithARemovedFile(t *testing.T) {
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	for _, removed := range []string{"theirs", "ours"} {
		t.Run(removed, func(t *testing.T) {
			recordedRepo(t, remove("One", "a", "b"), 2)
			git(t, "branch", "-f", "start")
			sides := map[string]string{"theirs": remove("One", "a"), "ours": remove("One", "a")}
			sides[removed] = remove("One")
			for _, branch := range []string{"theirs", "ours"} {
				git(t, "switch", "-q", "-c", branch, "start")
				put(t, map[string]string{"lib/lib.go": libHead + sides[branch]})
				succeed(t, "baseline", "update", "--base=start")
				commitAll(t)
			}
			git(t, "update-ref", "refs/remotes/origin/main", "theirs")
			if err := gitFails("merge", "origin/main"); err == nil {
				t.Fatal("no conflict")
			}
			put(t, map[string]string{"lib/lib.go": libHead + remove("One")})
			code, stdout, stderr := run("baseline", "update")
			if code != 0 || !strings.HasSuffix(stdout, "next: git add '"+file+"'\n"+matches) {
				t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
			}
			if _, err := os.Stat(file); err == nil {
				t.Error("the file is still there")
			}
			git(t, "add", file, "lib/lib.go")
			wantRun(t, "merged", 0, "")
		})
	}
}

// What a branch recorded itself stays when it takes in a conflict.
func TestBaselineUpdateAfterAConflictKeepsWhatTheBranchRecorded(t *testing.T) {
	recordedRepo(t, remove("One", "a")+"\nvar x = 1\n"+remove("Two", "b"), 2)
	put(t, map[string]string{"lib/any.go": "package lib\n\nvar V interface{}\n"})
	commitAll(t)
	git(t, "branch", "-f", "start")
	git(t, "switch", "-q", "-c", "theirs", "start")
	put(t, map[string]string{"lib/lib.go": libHead + remove("One") + "\nvar x = 1\n" + remove("Two", "b")})
	succeed(t, "baseline", "update", "--base=start")
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "theirs")
	git(t, "switch", "-q", "-c", "ours", "start")
	put(t, map[string]string{
		"lib/lib.go":   libHead + remove("One", "a") + "\nvar x = 1\n" + remove("Two"),
		".golyze.yaml": dropped + "  modernize/any: error\n",
	})
	succeed(t, "baseline", "update", "--base=start")
	commitAll(t)
	if err := gitFails("merge", "origin/main"); err == nil {
		t.Fatal("no conflict")
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 || !strings.HasSuffix(stdout, matches) {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantRun(t, "merged", 0, "0 findings (1 in the baseline not shown)\n")
}

// Only the first of two commits conflicts in a rebase. The numbers of the second one
// are then those of the code too.
func TestBaselineUpdateAfterARebaseOfSeveralCommits(t *testing.T) {
	const first, second = "\nvar x = 1\n", "\nvar y = 1\n"
	recordedRepo(t, remove("One", "a")+first+remove("Two", "b")+second+remove("Zero", "c"), 3)
	git(t, "branch", "-f", "start")
	commit := func(src string) {
		t.Helper()
		put(t, map[string]string{"lib/lib.go": libHead + src})
		succeed(t, "baseline", "update", "--base=start")
		commitAll(t)
	}
	git(t, "switch", "-q", "-c", "theirs", "start")
	commit(remove("One") + first + remove("Two", "b") + second + remove("Zero", "c"))
	git(t, "update-ref", "refs/remotes/origin/main", "theirs")
	git(t, "switch", "-q", "-c", "ours", "start")
	commit(remove("One", "a") + first + remove("Two") + second + remove("Zero", "c"))
	put(t, map[string]string{"app/more.go": "package app\n"})
	commitAll(t)
	if err := gitFails("rebase", "origin/main"); err == nil {
		t.Fatal("no conflict")
	}
	succeed(t, "baseline", "update")
	git(t, "add", "-A")
	git(t, "-c", "core.editor=true", "rebase", "--continue")
	const file = ".golyze/baseline/govet/unusedresult.yaml"
	if data, err := os.ReadFile(file); err != nil || string(data) != "\"lib:Zero@lib.go\": 1\n" {
		t.Errorf("%q, %v", data, err)
	}
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != matches {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A branch that renamed a rule has the record of the default branch under the new ID.
func TestBaselineUpdateAfterAConflictOfARenamedRule(t *testing.T) {
	shop := func(calls ...string) string {
		src := "package shop\n"
		for i, c := range calls {
			src += "\nfunc " + string(rune('A'+i)) + "() {\n" + c + "}\n"
		}
		return src
	}
	const found = "\tprintln(1)\n"
	shopRepo(t, map[string]string{
		rulesFile:      rulesOf(callsRule{Name: "noprintln", Func: "println", Message: "no println"}),
		".golyze.yaml": "rules:\n  local/noprintln: error\n",
		"shop.go":      shop(found, found, found),
	})
	commitAll(t)
	succeed(t, "baseline", "update")
	commitAll(t)
	git(t, "branch", "-f", "start")
	git(t, "switch", "-q", "-c", "theirs")
	put(t, map[string]string{"shop.go": shop("", found, found)})
	succeed(t, "baseline", "update", "--base=start")
	commitAll(t)
	git(t, "switch", "-q", "-c", "ours", "start")
	edit(t, rulesFile, `"noprintln"`, `"quiet"`)
	succeed(t, "rule", "rename", "local/noprintln", "local/quiet")
	put(t, map[string]string{"shop.go": shop(found, "", found)})
	succeed(t, "baseline", "update", "--base=start")
	commitAll(t)
	if err := gitFails("merge", "theirs"); err == nil {
		t.Fatal("no conflict")
	}
	put(t, map[string]string{"shop.go": shop("", "", found)})
	succeed(t, "baseline", "update", "--base=theirs")
	git(t, "add", "-A")
	if data, err := os.ReadFile(".golyze/baseline/local/quiet.yaml"); err != nil || string(data) != "\".:C@shop.go\": 1\n" {
		t.Errorf("%q, %v", data, err)
	}
	if _, err := os.Stat(".golyze/baseline/local/noprintln.yaml"); err == nil {
		t.Error("the record of the old ID is still there")
	}
	wantRun(t, "merged", 0, "0 findings (1 in the baseline not shown)\n")
}

func gitFails(args ...string) error { return exec.Command("git", args...).Run() }
