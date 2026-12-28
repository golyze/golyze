package cli

import (
	"strings"
	"testing"
)

const relHead = "package lib\n\nimport \"errors\"\n"

// releaseRepo has a release branch, checked out, with a finding of its own that its
// second commit recorded, and one that both branches have recorded.
func releaseRepo(t *testing.T) {
	t.Helper()
	recordedRepo(t, remove("Old", "a"), 1)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x")})
	commitAll(t)
	succeed(t, "baseline", "update", "--base=HEAD")
	commitAll(t)
}

func TestBaselineUpdateKeepsWhatTheBranchCommitted(t *testing.T) {
	const both = "lib:Old:govet/unusedresult 1\nlib:Release:govet/unusedresult 1\n"
	update := func(t *testing.T, code int, want, entries string) {
		t.Helper()
		got, stdout, stderr := run("baseline", "update")
		if out := message.ReplaceAllString(stdout, "$1 $2"); got != code || out != want {
			t.Errorf("exit %d, want %d\n%swant\n%sstderr: %s", got, code, out, want, stderr)
		}
		if got := written(loadRecord(t).Violations); got != entries {
			t.Errorf("record\n%swant\n%s", got, entries)
		}
	}
	releaseRepo(t)
	update(t, 0, matches, both)
	// The record is of the code that was committed with it, not of what comes later.
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "y")})
	update(t, 1, "lib/release.go:6 govet/unusedresult\n"+refusal+lowered+"1 fewer\n"+refusedFindings(1), "lib:Old:govet/unusedresult 1\n")
	git(t, "checkout", "-q", ".")
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x", "y")})
	commitAll(t)
	if code, _, _ := run("baseline", "update"); code != 1 {
		t.Errorf("one more, committed: exit %d, want 1", code)
	}
}

func TestBaselineUpdateAfterAConflictOfACherryPick(t *testing.T) {
	releaseRepo(t)
	git(t, "branch", "-f", "release")
	git(t, "switch", "-q", "-c", "fix", "origin/main")
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old")})
	succeed(t, "baseline", "update")
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "switch", "-q", "release")
	if err := gitFails("cherry-pick", "fix"); err == nil {
		t.Fatal("no conflict")
	}
	code, stdout, stderr := run("baseline", "update")
	if code != 0 || !strings.Contains(stdout, " (HEAD), and applied what the change did\n") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got, want := written(loadRecord(t).Violations), "lib:Release:govet/unusedresult 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	wantRun(t, "picked", 0, "0 findings (1 in the baseline not shown)\n")
}

func TestBaselineOfADirectoryThatBecameAModule(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"app/app.go": "package app\n", "lib/go.mod": "module example.com/lib\n\ngo 1.27\n"})
	if code, stdout, stderr := run("baseline"); code != 0 || stdout != "no recorded violations\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	updates(t, 0, lowered+"no recorded violations left\n"+matches, "")
}

func TestBaselineOfARuleWithAPremiseThatDoesNotHold(t *testing.T) {
	gomod := func(version string) string { return "module example.com/m\n\ngo " + version + "\n" }
	module(t, map[string]string{
		"go.mod": gomod("1.21"), "a.go": calledParam,
		".golyze.yaml": "rules:\n  local/r: { level: error, premise: { go: \"<1.22\" } }\n",
		rulesFile:      noCalls("r", "println"),
	})
	record(t, 0, "recorded 1 finding in FILE\n")
	put(t, map[string]string{"go.mod": gomod("1.24")})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "local/r  1 (premise)\n"},
		{[]string{"--findings"}, "0 recorded findings; 1 more in the record where the premise of the rule does not hold\n"},
	} {
		if code, stdout, stderr := run(append([]string{"baseline"}, tc.args...)...); code != 0 || stdout != tc.want {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", tc.args, code, stdout, stderr)
		}
	}
}

func TestBaselineTargetsWithoutASlash(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"go.work": "go 1.27\n\nuse (\n\t.\n\t./app2\n)\n", "app2/go.mod": "module app2\n\ngo 1.27\n", "app2/a.go": "package app2\n"})
	for target, want := range map[string]string{"work": "govet/unusedresult  1\n", "app2": "no recorded violations\n"} {
		if code, stdout, stderr := run("baseline", target); code != 0 || stdout != want {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", target, code, stdout, stderr)
		}
	}
	if code, _, stderr := run("baseline", "lits"); code != 2 || !strings.Contains(stderr, `unknown baseline command "lits"`) {
		t.Errorf("exit %d, stderr %q", code, stderr)
	}
}
