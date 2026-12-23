package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The room that a fix left in the baseline is not for what a later change adds.
func TestRunChangedReportsWhatAFixLeftRoomFor(t *testing.T) {
	changedRepo(t)
	const two = "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\")\n\tos.Remove(\"b\")\n}\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": two})
	record(t, 0, "recorded 2 findings in FILE\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(two, "\tos.Remove(\"b\")\n", "", 1)})
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(two, "\tos.Remove(\"b\")\n", "\tos.Remove(\"c\")\n", 1)})
	wantRun(t, "within the allowance", 0, "0 findings (2 in the baseline not shown)\n")
	const added = "lib/lib.go:7 errcheck/unchecked-error\n1 new since HEAD (1 existing not shown)\n"
	wantSinceHead(t, 1, added)

	compacted(t, "folded in 1 approval file; the baseline has 2 findings, 0 fewer than before\n")
	wantSinceHead(t, 1, added)
}

func TestRunChangedLeavesOutWhatTheChangeRecords(t *testing.T) {
	changedRepo(t)
	const old = "\tos.Remove(\"a\")\n"
	more := strings.Replace(oldViolation, old, old+"\tos.Remove(\"b\")\n", 1)
	put(t, map[string]string{"lib/lib.go": more})
	const added = "lib/lib.go:7 errcheck/unchecked-error\n1 new since HEAD (1 existing not shown)\n"
	wantSinceHead(t, 1, added)

	// One is the violation that was there, so the new one is not allowed.
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \"lib:Old:errcheck/unchecked-error\": 1\n"})
	wantSinceHead(t, 1, added)

	record(t, 0, "recorded 1 finding in FILE\n")
	const left = "0 new since HEAD (1 existing and 1 newly in the baseline not shown)\n"
	wantSinceHead(t, 0, left)
	wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./app")
	if code, stdout, stderr := run("run", "--changed=HEAD", "--format", "json"); code != 0 || !strings.Contains(stdout, `"InBaseline":1,`) {
		t.Errorf("json: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	compacted(t, "folded in 2 approval files; the baseline has 2 findings, 0 fewer than before\n")
	wantSinceHead(t, 0, left)

	put(t, map[string]string{"lib/lib.go": strings.Replace(more, old, old+old, 1)})
	wantSinceHead(t, 1, "lib/lib.go:7 errcheck/unchecked-error\nlib/lib.go:8 errcheck/unchecked-error\n2 new since HEAD (1 existing not shown)\n")
	commitAll(t)
	wantSinceHead(t, 0, "0 new since HEAD (3 existing not shown)\n")

	put(t, map[string]string{".golyze/approvals/2.yaml": "violations: 3\n"})
	if code, stdout, stderr := run("run", "--changed=HEAD"); code != 2 || stdout != "" || !strings.Contains(stderr, "2.yaml: ") {
		t.Errorf("unreadable: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// The baseline moves with its module.
func TestRunChangedWithTheBaselineOfAMovedModule(t *testing.T) {
	changedRepo(t)
	put(t, map[string]string{"svc/go.mod": "module example.com/svc\n\ngo 1.25\n", "svc/a.go": strings.Replace(removeA, "package m", "package svc", 1), "svc/.golyze/approvals/1.yaml": "violations:\n  \".:A:errcheck/unchecked-error\": 3\n"})
	commitAll(t)
	if err := os.Rename("svc", "moved"); err != nil {
		t.Fatal(err)
	}
	t.Chdir("moved")
	wantSinceHead(t, 0, "0 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{"a.go": strings.Replace(strings.Replace(removeA, "package m", "package svc", 1), "\"b\")\n", "\"b\")\n\tos.Remove(\"c\")\n", 1)})
	wantSinceHead(t, 1, "a.go:8 errcheck/unchecked-error\n1 new since HEAD (2 existing not shown)\n")
}

// Which of two findings with the same text is new decides whether the baseline
// allows it.
func TestRunChangedRecordsNextToAMovedFunction(t *testing.T) {
	changedRepo(t)
	added := strings.Replace(oldViolation, "func Old()", "func New()", 1)
	put(t, map[string]string{"lib/lib.go": added, "lib/old.go": "package lib\n\nimport \"os\"\n\nfunc Old() {\n\tos.Remove(\"a\")\n}\n"})
	wantSinceHead(t, 1, "lib/lib.go:6 errcheck/unchecked-error\n1 new since HEAD (1 existing not shown)\n")
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \"lib:New:errcheck/unchecked-error\": 1\n"})
	wantSinceHead(t, 0, "0 new since HEAD (1 existing and 1 newly in the baseline not shown)\n")
}

// What golyze says of a comment of another tool follows the findings under it,
// and is recorded like any.
func TestRunChangedRecordsACommentOfAnotherTool(t *testing.T) {
	changedRepo(t)
	remove := func(name, args string) string {
		return "\nfunc " + name + "() {\n\tos.Remove(" + args + ") //nolint:errcheck\n}\n"
	}
	const head = "package lib\n\nimport \"os\"\n\nfunc Load() {}\n"
	put(t, map[string]string{"lib/lib.go": head + remove("Old", "\"a\"")})
	record(t, 0, "recorded 2 findings in FILE\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": head + remove("New", "\"a\"") + remove("Old", "\"a\"")})
	wantSinceHead(t, 1, "lib/lib.go:8 errcheck/unchecked-error\nlib/lib.go:8 golyze/foreign-suppression\n2 new since HEAD (2 existing not shown)\n")
	put(t, map[string]string{".golyze/approvals/1.yaml": "violations:\n  \"lib:New:errcheck/unchecked-error\": 1\n"})
	wantSinceHead(t, 1, "lib/lib.go:8 golyze/foreign-suppression\n1 new since HEAD (2 existing and 1 newly in the baseline not shown)\n")
	record(t, 0, "recorded 1 finding in FILE\n")
	wantSinceHead(t, 0, "0 new since HEAD (2 existing and 2 newly in the baseline not shown)\n")

	put(t, map[string]string{"lib/lib.go": head + strings.ReplaceAll(remove("New", "\"a\"")+remove("Old", "\"a\""), " //nolint:errcheck", "")})
	if got, want := compacted(t, "folded in 3 approval files; the baseline has 2 findings, 2 fewer than before\n"), "  \"lib:New:errcheck/unchecked-error\": 1\n  \"lib:Old:errcheck/unchecked-error\": 1\n"; got != want {
		t.Errorf("snapshots:\n%swant:\n%s", got, want)
	}
}

// golyze baseline move keeps the total, so it makes no room for new violations.
func TestRunChangedReportsWhatComesWithAMove(t *testing.T) {
	remove := func(name string, args ...string) string {
		src := "\nfunc " + name + "() {\n"
		for _, a := range args {
			src += "\tos.Remove(\"" + a + "\")\n"
		}
		return src + "}\n"
	}
	const head = "package lib\n\nimport \"os\"\n\nfunc Load() {}\n"
	for name, tc := range map[string]struct {
		recorded, base, now string
		code                int
		want                string
	}{
		"more than was there": {remove("Old", "a", "b"), remove("Old", "a", "b"), remove("New", "a", "b", "c"), 1, "lib/lib.go:10 errcheck/unchecked-error\n1 new since HEAD (2 existing not shown)\n"},
		"room of a fix":       {remove("Old", "a", "b"), remove("Old", "a"), remove("New", "a", "c"), 1, "lib/lib.go:9 errcheck/unchecked-error\n1 new since HEAD (1 existing not shown)\n"},
		"only a move":         {remove("Old", "a", "b"), remove("Old", "a", "b"), remove("New", "a", "b"), 0, "0 new since HEAD (2 existing not shown)\n"},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"lib/lib.go": head + tc.recorded})
			record(t, 0, "recorded 2 findings in FILE\n")
			put(t, map[string]string{"lib/lib.go": head + tc.base})
			commitAll(t)
			put(t, map[string]string{"lib/lib.go": head + tc.now})
			if code, _, stderr := run("baseline", "move", "lib:Old:errcheck/unchecked-error", "lib:New:errcheck/unchecked-error"); code != 0 {
				t.Fatal(stderr)
			}
			wantSinceHead(t, tc.code, tc.want)
			if tc.code == 0 {
				put(t, map[string]string{"lib/lib.go": head + tc.now + remove("Other", "x")})
				record(t, 0, "recorded 1 finding in FILE\n")
				wantSinceHead(t, 0, "0 new since HEAD (2 existing and 1 newly in the baseline not shown)\n")
			}
		})
	}
}

// Of names that move on in turn, the old one is there again.
func TestRunChangedReportsWhatComesWithTwoMoves(t *testing.T) {
	changedRepo(t)
	const head = "package lib\n\nimport \"os\"\n\nfunc Load() {}\n\n"
	const one, two = "func %s() {\n\tos.Remove(\"a\")\n}\n", "func %s() {\n\tos.Remove(\"b\")\n\tos.Remove(\"c\")\n}\n"
	put(t, map[string]string{"lib/lib.go": head + fmt.Sprintf(one, "A") + fmt.Sprintf(two, "B")})
	record(t, 0, "recorded 3 findings in FILE\n")
	put(t, map[string]string{"lib/lib.go": head + fmt.Sprintf(one, "A") + "func B() {}\n"})
	commitAll(t)
	for _, step := range []struct{ code, from, to string }{
		{fmt.Sprintf(one, "A") + "func C() {}\n", "B", "C"},
		{fmt.Sprintf(one, "B") + fmt.Sprintf(two, "C"), "A", "B"},
	} {
		put(t, map[string]string{"lib/lib.go": head + step.code})
		if code, _, stderr := run("baseline", "move", "lib:"+step.from+":errcheck/unchecked-error", "lib:"+step.to+":errcheck/unchecked-error"); code != 0 {
			t.Fatal(stderr)
		}
	}
	wantSinceHead(t, 1, "lib/lib.go:11 errcheck/unchecked-error\nlib/lib.go:12 errcheck/unchecked-error\n2 new since HEAD (1 existing not shown)\n")
}

// The message of some rules names the function, so nothing tells after a rename
// that the finding was there.
func TestRunChangedWithARenameInTheMessage(t *testing.T) {
	changedRepo(t)
	body := "() {\n" + strings.Repeat("\tif len(os.Args) > 1 {\n\t\treturn\n\t}\n", 4) + "}\n"
	const head = "package lib\n\nimport \"os\"\n\nfunc Load() {}\n"
	put(t, map[string]string{"golyze.yaml": "rules:\n  gocyclo/high-complexity: { level: error, options: { min-complexity: 3 } }\n", "lib/lib.go": head + "\nfunc F" + body})
	record(t, 0, "recorded 1 finding in FILE\n")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": head + "\nfunc G" + body})
	if code, _, stderr := run("baseline", "move", "lib:F:gocyclo/high-complexity", "lib:G:gocyclo/high-complexity"); code != 0 {
		t.Fatal(stderr)
	}
	wantSinceHead(t, 0, "0 new since HEAD (0 existing and 1 newly in the baseline not shown)\n")
	put(t, map[string]string{"lib/more.go": "package lib\n\nimport \"os\"\n\nfunc H" + body})
	record(t, 0, "recorded 1 finding in FILE\n")
	wantSinceHead(t, 0, "0 new since HEAD (0 existing and 2 newly in the baseline not shown)\n")
}
