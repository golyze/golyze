package cli

import (
	"os"
	"os/exec"
	"path/filepath"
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
	const both = "lib:Old@lib.go:govet/unusedresult 1\nlib:Release@release.go:govet/unusedresult 1\n"
	releaseRepo(t)
	wantUpdated(t, 0, matches, both)
	// The record is of the code that was committed with it, not of what comes later.
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "y")})
	wantUpdated(t, 1, "lib/release.go:6 govet/unusedresult\n"+refusedSince("origin/main")+lowered+"1 fewer\n"+comparedWith(t, "origin/main")+refusedFindings(1), "lib:Old@lib.go:govet/unusedresult 1\n")
	git(t, "checkout", "-q", ".")
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x", "y")})
	commitAll(t)
	if code, _, _ := run("baseline", "update"); code != 1 {
		t.Errorf("one more, committed: exit %d, want 1", code)
	}
}

// A rebase that stops at the commit that recorded something has not committed it again yet.
func TestBaselineUpdateKeepsWhatARebasedBranchCommitted(t *testing.T) {
	const (
		old     = "lib:Old@lib.go:govet/unusedresult 1\n"
		release = "lib:Release@release.go:govet/unusedresult 1\n"
		topic   = "lib:Topic@topic.go:govet/unusedresult 1\n"
	)
	releaseRepo(t)
	git(t, "branch", "-f", "release")
	git(t, "switch", "-q", "-c", "topic", "origin/main")
	put(t, map[string]string{"lib/topic.go": relHead + remove("Topic", "x")})
	commitAll(t)
	succeed(t, "baseline", "update", "--base=HEAD")
	commitAll(t)
	if err := gitFails("rebase", "release"); err == nil {
		t.Fatal("no conflict")
	}
	code, stdout, stderr := run("baseline", "update")
	if code != 0 || !strings.HasPrefix(stdout, lowered+"2 more\nresolved the conflict in the record: ") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got, want := written(loadRecord(t).Violations), old+release+topic; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	git(t, "add", "-A")
	// What is edited while the rebase waits is in no commit.
	put(t, map[string]string{"lib/topic.go": relHead + remove("Topic", "z")})
	wantUpdated(t, 1, "lib/topic.go:6 govet/unusedresult\n"+refusedSince("origin/main")+lowered+"1 fewer\n"+comparedWith(t, "origin/main")+refusedFindings(1), old+release)
	put(t, map[string]string{"lib/topic.go": relHead + remove("Topic", "x")})
	succeed(t, "baseline", "update")
	git(t, "add", "-A")
	git(t, "-c", "core.editor=true", "rebase", "--continue")
	wantUpdated(t, 0, matches, old+release+topic)
}

// A merge that brings back what the default branch fixed adds the finding again: the side
// that still has it did not record it, also when its commits changed the record.
func TestBaselineUpdateRefusesWhatAMergeBringsBack(t *testing.T) {
	releaseRepo(t)
	git(t, "switch", "-q", "-c", "fix", "origin/main")
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old")})
	succeed(t, "baseline", "update")
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "switch", "-q", "feature")
	if err := gitFails("merge", "-q", "fix"); err == nil {
		t.Fatal("no conflict")
	}
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a")})
	for _, when := range []string{"in the merge", "after it"} {
		code, stdout, stderr := run("baseline", "update")
		if code != 1 || !strings.HasPrefix(stdout, "lib/lib.go:8:") || !strings.HasSuffix(stdout, refusedFindings(1)) {
			t.Errorf("%s: exit %d\n%s%s", when, code, stdout, stderr)
		}
		if got, want := written(loadRecord(t).Violations), "lib:Release@release.go:govet/unusedresult 1\n"; got != want {
			t.Errorf("%s: record\n%swant\n%s", when, got, want)
		}
		git(t, "add", "-A")
		git(t, "commit", "-q", "--allow-empty", "-m", "merged")
	}
}

// A number that the branch raised for an old finding is not one for a new finding beside
// it, which the same update refused. Once committed, the record alone does not tell.
func TestBaselineUpdateRefusesAgainAfterTheCommit(t *testing.T) {
	const one, two, off = "govet/unusedresult 1\n", "govet/unusedresult 2\n", "rules:\n  govet/unusedresult: off\n"
	code := func(name string, args ...string) string { return relHead + "\nvar x = 1\n" + remove(name, args...) }
	for name, tc := range map[string]struct {
		before, now      map[string]string // the files at the reference and after the change
		recorded         bool              // at the reference
		printed, at, has string
	}{
		"a rule that was turned on": {
			map[string]string{".golyze.yaml": off, "lib/a.go": code("F", "a")},
			map[string]string{".golyze.yaml": dropped, "lib/a.go": code("F", "a", "b")},
			false, "1 more\n", "lib/a.go:9", "lib:F@a.go:",
		},
		"a renamed function": {
			map[string]string{"lib/a.go": code("F", "a")},
			map[string]string{"lib/a.go": code("G", "a", "b")},
			true, "1 moved\n", "lib/a.go:9", "lib:G@a.go:",
		},
		"a renamed file": {
			map[string]string{"lib/a.go": code("F", "a")},
			map[string]string{"lib/b.go": code("F", "a", "b")},
			true, "1 moved\n", "lib/b.go:9", "lib:F@b.go:",
		},
	} {
		t.Run(name, func(t *testing.T) {
			changedRepo(t)
			removed(t, "lib/lib.go")
			put(t, map[string]string{"app/app.go": "package app\n"})
			put(t, tc.before)
			commitAll(t)
			git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			if tc.recorded {
				succeed(t, "baseline", "update")
				commitAll(t)
				git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			}
			removed(t, "lib/a.go")
			put(t, tc.now)
			refused := tc.at + " govet/unusedresult\n" + refusedSince("origin/main")
			wantUpdated(t, 1, refused+lowered+tc.printed+refusedFindings(1), tc.has+one)
			commitAll(t)
			for range 2 { // the first one commits nothing that the second one could take for its own
				wantUpdated(t, 1, refused+comparedWith(t, "origin/main")+refusedFindings(1), tc.has+one)
			}
			// What the branch records on purpose stays.
			wantUpdated(t, 0, lowered+"1 more\n"+matches, tc.has+two, "--base=HEAD")
			commitAll(t)
			wantUpdated(t, 0, matches, tc.has+two)
		})
	}
}

// The same without a commit in between: the function got another name after the branch had
// recorded its old finding.
func TestBaselineUpdateRefusesTheNewNameOfAFunction(t *testing.T) {
	const code, rule = "package lib\n\nfunc Good(x_a int) int {\n\treturn x_a\n}\n", "staticcheck/ST1003"
	changedRepo(t)
	put(t, map[string]string{".golyze.yaml": "rules:\n  " + rule + ": error\n", "app/app.go": "package app\n", "lib/lib.go": code})
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	succeed(t, "baseline", "update")
	commitAll(t)
	put(t, map[string]string{"lib/lib.go": strings.Replace(code, "Good", "Bad_name", 1)})
	exit, stdout, stderr := run("baseline", "update")
	if exit != 1 || !strings.HasPrefix(stdout, "lib/lib.go:3:6: ") || !strings.HasSuffix(stdout, refusedFindings(1)) {
		t.Errorf("exit %d, stdout %q, stderr %q", exit, stdout, stderr)
	}
	if got, want := written(loadRecord(t).Violations), "lib:Bad_name@lib.go:"+rule+" 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
}

// While a merge is in progress, what either side committed is committed.
func TestBaselineUpdateKeepsWhatAMergedBranchCommitted(t *testing.T) {
	const (
		old     = "lib:Old@lib.go:govet/unusedresult 1\n"
		release = "lib:Release@release.go:govet/unusedresult 1\n"
		topic   = "lib:Topic@topic.go:govet/unusedresult 1\n"
		still   = "lib:Still@still.go:govet/unusedresult 1\n"
	)
	file := func(name, fn string, args ...string) map[string]string {
		return map[string]string{"lib/" + name + ".go": relHead + remove(fn, args...)}
	}
	recorded := func(files map[string]string) {
		t.Helper()
		put(t, files)
		commitAll(t)
		succeed(t, "baseline", "update", "--base=HEAD")
		commitAll(t)
	}
	releaseRepo(t)
	git(t, "branch", "-f", "release")
	git(t, "switch", "-q", "-c", "topic")
	recorded(file("topic", "Topic", "x"))
	git(t, "switch", "-q", "release")
	put(t, map[string]string{"app/more.go": "package app\n"})
	commitAll(t)

	git(t, "merge", "-q", "--no-ff", "--no-commit", "topic")
	wantUpdated(t, 0, matches, old+release+topic)
	wantUpdated(t, 0, matches, old+release+topic, "--base=HEAD")
	// Both sides have the finding of the release branch, which makes no room for a second one.
	put(t, file("release", "Release", "x", "y"))
	refused := "lib/release.go:6 govet/unusedresult\n" + refusedSince("origin/main") + "lib/release.go:7 govet/unusedresult\n" + refusedSince("origin/main")
	wantUpdated(t, 1, refused+lowered+"1 fewer\n"+comparedWith(t, "origin/main")+refusedFindings(2), old+topic)
	put(t, file("release", "Release", "x"))
	// What the merge itself edits is in no commit, and its entry was in one.
	put(t, file("topic", "Topic", "z"))
	wantUpdated(t, 1, "lib/topic.go:6 govet/unusedresult\n"+refusedSince("origin/main")+lowered+"1 more, 1 fewer\n"+comparedWith(t, "origin/main")+refusedFindings(1), old+release)
	git(t, "checkout", "-q", ".")
	git(t, "merge", "--abort")

	recorded(file("still", "Still", "x"))
	if err := gitFails("merge", "-q", "topic"); err == nil {
		t.Fatal("no conflict")
	}
	code, stdout, stderr := run("baseline", "update")
	if code != 0 || !strings.HasPrefix(stdout, lowered+"3 more\nresolved the conflict in the record: ") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if got, want := written(loadRecord(t).Violations), old+release+still+topic; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	commitAll(t)
	wantUpdated(t, 0, matches, old+release+still+topic)
}

// git log prints what it found out about a signature before the commit that it was asked for.
func TestBaselineUpdateWithSignedCommits(t *testing.T) {
	releaseRepo(t)
	gpg := filepath.Join(t.TempDir(), "gpg")
	const script = "#!/bin/sh\ncase \"$*\" in\n*--verify*) echo 'gpg: Good signature' >&2 ;;\n" +
		"*) cat >/dev/null; printf -- '-----BEGIN PGP SIGNATURE-----\\n\\nx\\n-----END PGP SIGNATURE-----\\n'; printf '\\n[GNUPG:] SIG_CREATED \\n' >&2 ;;\nesac\n"
	if err := os.WriteFile(gpg, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, "config", "gpg.program", gpg)
	git(t, "config", "log.showSignature", "true")
	git(t, "commit", "-q", "--amend", "--no-edit", "--gpg-sign=key")
	if out, err := exec.Command("git", "log", "-1", "--format=%H").Output(); err != nil || !strings.HasPrefix(string(out), "gpg: Good signature\n") {
		t.Fatalf("git log shows no signature: %q, %v", out, err)
	}
	wantUpdated(t, 0, matches, "lib:Old@lib.go:govet/unusedresult 1\nlib:Release@release.go:govet/unusedresult 1\n")
}

// What --base recorded is gone after an update without it, unless it was committed, and
// the output says so (#1149).
func TestBaselineUpdateNamesWhatWasNotCommitted(t *testing.T) {
	const (
		old   = "lib:Old@lib.go:govet/unusedresult 1\n"
		again = "if golyze baseline update --base REV recorded what was taken out, run that again, and commit the record before the next update\n"
	)
	found := func(lines ...string) (out string) {
		for _, line := range lines {
			out += "lib/release.go:" + line + " govet/unusedresult\n" + refusedSince("origin/main")
		}
		return out
	}
	for _, tc := range []struct{ name, code, record, line string }{
		{"one of two", remove("Old", "a"), old, "1 taken out that was not committed\n"},
		{"all", "", "", "1 taken out that was not committed\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changedRepo(t)
			put(t, map[string]string{"lib/lib.go": libHead + tc.code})
			succeed(t, "baseline", "update")
			commitAll(t)
			git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x")})
			commitAll(t)
			const both = "lib:Release@release.go:govet/unusedresult 1\n"
			wantUpdated(t, 0, lowered+"1 more\n"+matches, tc.record+both, "--base=HEAD")
			wantUpdated(t, 1, found("6")+lowered+tc.line+comparedWith(t, "origin/main")+again+refusedFindings(1), tc.record)
			// A second run records nothing, and has nothing to take out.
			wantUpdated(t, 1, found("6")+comparedWith(t, "origin/main")+refusedFindings(1), tc.record)
			wantUpdated(t, 0, lowered+"1 more\n"+matches, tc.record+both, "--base=HEAD")
			commitAll(t)
			wantUpdated(t, 0, matches, tc.record+both)
		})
	}
	t.Run("beside a committed one", func(t *testing.T) {
		releaseRepo(t)
		put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x", "y")})
		commitAll(t)
		wantUpdated(t, 0, lowered+"1 more\n"+matches, old+"lib:Release@release.go:govet/unusedresult 2\n", "--base=HEAD")
		// The commit after the record edited the function, so that both are refused.
		wantUpdated(t, 1, found("6", "7")+lowered+"1 fewer, 1 taken out that was not committed\n"+comparedWith(t, "origin/main")+again+refusedFindings(2), old)
	})
	t.Run("in code that is not committed", func(t *testing.T) {
		recordedRepo(t, remove("Old", "a"), 1)
		git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
		put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a", "b")})
		path := ".golyze/baseline/govet/unusedresult.yaml"
		put(t, map[string]string{path: strings.Replace(read(t, path), "1", "2", 1)})
		code, stdout, stderr := run("baseline", "update")
		if code != 1 || !strings.Contains(stdout, lowered+"1 taken out that was not committed\n") || strings.Contains(stdout, "--base") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	})
}

// refusedSince is refusal with another revision than HEAD.
func refusedSince(rev string) string { return strings.Replace(refusal, "HEAD", rev, 1) }

// comparedWith is the line about --base after a refusal, for a branch that forked from
// the tip of the default branch.
func comparedWith(t *testing.T, branch string) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", branch).Output()
	if err != nil {
		t.Fatal(err)
	}
	return "compared with " + string(out[:12]) + ", the merge base with " + branch + "; if this change started from another commit, as on a release branch, pass that one with --base REV\n"
}

// What a release branch added long ago is refused by default, and the output leads to
// the revision with which it is recorded.
func TestBaselineUpdateNamesWhatItComparedWith(t *testing.T) {
	const found = "lib/release.go:6 govet/unusedresult\n"
	changedRepo(t)
	put(t, map[string]string{"lib/lib.go": libHead})
	commitAll(t)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x")})
	commitAll(t)
	update := func(name string, code int, want string, args ...string) {
		t.Helper()
		if !wantOutput(t, places, code, want, append([]string{"baseline", "update"}, args...)...) {
			t.Log("that was:", name)
		}
	}
	update("from the default branch", 1, found+refusedSince("origin/main")+comparedWith(t, "origin/main")+refusedFindings(1))
	update("--base of the default branch", 1, found+refusedSince("origin/main")+refusedFindings(1), "--base=origin/main")
	update("--base where the change started", 0, lowered+"1 more\n"+matches, "--base=HEAD")
	commitAll(t)

	// No commit has the refused code.
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	put(t, map[string]string{"lib/release.go": relHead + remove("Release", "x", "y")})
	update("uncommitted code on the default branch", 1, "lib/release.go:7 govet/unusedresult\n"+refusedSince("origin/main")+refusedFindings(1))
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
	if got, want := written(loadRecord(t).Violations), "lib:Release@release.go:govet/unusedresult 1\n"; got != want {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	wantRun(t, "picked", 0, "0 findings (1 in the baseline not shown)\n")
}

func TestBaselineOfADirectoryThatBecameAModule(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	put(t, map[string]string{"app/app.go": "package app\n", "lib/go.mod": "module example.com/lib\n\ngo 1.27\n"})
	if code, stdout, stderr := run("baseline"); code != 0 || stdout != "1 recorded finding is gone; run: golyze baseline update\n" {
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
