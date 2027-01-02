package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

const (
	behindOne = "this branch does not have 1 commit of main, and lines about what only that commit changed are left out"
	fromStart = "; to compare with where the branch started, pass --new=COMMIT\n"
	assignOn  = printfRules + "  govet/assign: error\n"
	ignored   = "package m\n\nfunc S(x int) { x = x } //golyze:ignore govet/assign why\n"
)

// diverge makes main and topic from one commit that has a finding in i.go with its entry,
// does something on each, and leaves topic checked out.
func diverge(t *testing.T, onTopic, onMain func(t *testing.T)) {
	t.Helper()
	repository(t, map[string]string{"go.mod": withGo("1.27"), ".golyze.yaml": printfRules, "m.go": "package m\n", "s.go": ignored, "i.go": wrongPrintf, printfRecord: "\".:G@i.go\": 1\n"})
	git(t, "checkout", "-q", "-b", "topic")
	onTopic(t)
	commitAll(t)
	git(t, "checkout", "-q", "main")
	onMain(t)
	commitAll(t)
	git(t, "checkout", "-q", "topic")
}

func wantSinceMain(t *testing.T, code int, want string) {
	t.Helper()
	wantQuiet(t, placesAtCommit, code, want, "run", "--new=main")
}

// The lines about a change are for the reviewer of the branch, so they have all that the
// branch did itself, and nothing that only commits did which it does not have.
func TestRunNewOnABranchBehindTheRevision(t *testing.T) {
	const (
		lower    = "weaker: .golyze.yaml:2: govet/printf went from error to warning\n"
		existing = "0 new since main (1 existing not shown)\n"
	)
	other := func(t *testing.T) { put(t, map[string]string{"n.go": "package m\n"}) }
	lowerIt := func(t *testing.T) {
		put(t, map[string]string{".golyze.yaml": strings.Replace(printfRules, "govet/printf: error", "govet/printf: warning", 1)})
	}
	fixAndTurnOn := func(t *testing.T) {
		put(t, map[string]string{"i.go": fixedPrintf, ".golyze.yaml": assignOn, "s.go": "package m\n\nfunc S(x int) {}\n"})
		removed(t, ".golyze/baseline")
	}
	for _, test := range []struct {
		name            string
		onTopic, onMain func(t *testing.T)
		code            int
		want            string
	}{
		{"what only main did", other, fixAndTurnOn, 0, behindOne + fromStart + existing},
		{"nothing to say", other, func(t *testing.T) { put(t, map[string]string{"o.go": "package m\n"}) }, 0, existing},
		{"both changed the configuration", lowerIt, func(t *testing.T) { put(t, map[string]string{".golyze.yaml": assignOn}) }, 0,
			lower + behindOne + fromStart + existing},
		{"the branch recorded a finding too", func(t *testing.T) {
			put(t, map[string]string{"t.go": strings.Replace(wrongPrintf, "G()", "T()", 1), printfRecord: "\".:G@i.go\": 1\n\".:T@t.go\": 1\n"})
		}, fixAndTurnOn, 1, "t.go:5 govet/printf\n" + oneRecorded + behindOne + fromStart + "1 new since main (1 existing not shown)\n"},
		{"a finding that main fixed and nobody recorded", func(t *testing.T) { removed(t, ".golyze/baseline") }, func(t *testing.T) {
			put(t, map[string]string{"i.go": fixedPrintf})
			removed(t, ".golyze/baseline")
		}, 1, isNew + "this branch does not have 1 commit of main, and 1 finding is in code that only that commit changed (i.go:5)" + fromStart + "1 new since main (0 existing not shown)\n"},
		{"the branch edited the code that main fixed", func(t *testing.T) {
			put(t, map[string]string{"i.go": strings.Replace(wrongPrintf, "func G() {", "func G() { println();", 1)})
		}, func(t *testing.T) { put(t, map[string]string{"i.go": fixedPrintf}) }, 1, isNew + "1 new since main (0 existing not shown)\n"},
		{"both added a function with the same mistake", func(t *testing.T) {
			put(t, map[string]string{"t.go": strings.Replace(wrongPrintf, "G()", "T()", 1)})
		}, func(t *testing.T) { put(t, map[string]string{"u.go": strings.Replace(wrongPrintf, "G()", "U()", 1)}) }, 1, "t.go:5 govet/printf\n1 new since main (1 existing not shown)\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			diverge(t, test.onTopic, test.onMain)
			wantSinceMain(t, test.code, test.want)
		})
	}
}

// A shallow clone cannot tell that main added the other finding on its own, and a run that
// passes there would hide the new one.
func TestRunNewInAShallowCloneWithoutTheMergeBase(t *testing.T) {
	diverge(t, func(t *testing.T) {
		put(t, map[string]string{"t.go": strings.Replace(wrongPrintf, "G()", "T()", 1)})
	}, func(t *testing.T) {
		put(t, map[string]string{"u.go": strings.Replace(wrongPrintf, "G()", "U()", 1)})
	})
	origin := "file://" + filepath.ToSlash(workingDir(t))
	clones := t.TempDir()
	t.Chdir(clones)
	git(t, "clone", "-q", origin, "whole")
	git(t, "clone", "-q", "--depth=1", "--no-single-branch", origin, "shallow")
	t.Chdir("whole")
	wantQuiet(t, placesAtCommit, 1, "t.go:5 govet/printf\n1 new since origin/main (1 existing not shown)\n", "run", "--new=origin/main")
	t.Chdir(filepath.Join(clones, "shallow"))
	for _, args := range [][]string{{"run", "--new=origin/main"}, {"baseline", "update", "--base=origin/main"}} {
		code, stdout, stderr := run(args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "=origin/main: this shallow clone does not have the commit where HEAD and that revision parted") || !strings.Contains(stderr, "run git fetch --unshallow origin ") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
}

// A revert of a fix from before the branch keeps its line while main goes on, and so does
// the merge commit of the two.
func TestRunNewWithARevertOnABranchBehindTheRevision(t *testing.T) {
	fixedRepo(t)
	git(t, "checkout", "-q", "-b", "topic")
	revert(t, "HEAD")
	commitAll(t)
	git(t, "checkout", "-q", "main")
	put(t, map[string]string{".golyze.yaml": assignOn})
	commitAll(t)
	git(t, "checkout", "-q", "topic")
	const existing = "0 new since main (1 existing not shown)\n"
	back := backIn("i.go:5") + oneRecorded
	wantSinceMain(t, 0, back+behindOne+fromStart+existing)

	_, stdout, _ := run("run", "--new=main", "--format=json")
	var out struct {
		Behind      *report.Behind
		BroughtBack []report.BroughtBack
		Weaker      []report.Weaker
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatal(err)
	}
	if out.Behind == nil || out.Behind.Commits != 1 || len(out.Behind.MergeBase) != 40 || len(out.BroughtBack) != 1 || len(out.Weaker) != 0 {
		t.Errorf("%+v", out)
	}

	git(t, "merge", "-q", "--no-ff", "--no-commit", "main")
	wantSinceMain(t, 0, back+existing)
	git(t, "checkout", "-q", "--force", "--detach", "main")
	git(t, "merge", "-q", "--no-ff", "-m", "merge", "topic")
	wantSinceMain(t, 0, back+existing)
}
