package cli

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// What a change recorded itself goes when it removes the code again, although the
// code before the change did not have the declaration.
func TestBaselineUpdateOfWhatTheChangeRecorded(t *testing.T) {
	for name, tc := range map[string]struct{ now, printed, entries string }{
		"removed":       {"", lowered + "1 fewer\n", ""},
		"renamed again": {remove("Third", "a"), lowered + "1 more, 1 fewer\n", "lib:Third@lib.go:govet/unusedresult 1\n"},
	} {
		t.Run(name, func(t *testing.T) {
			const other = "lib:Other@lib.go:govet/unusedresult 1\n"
			recordedRepo(t, remove("First", "a")+remove("Other", "x"), 2)
			git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
			step := func(code, want, entries string) {
				t.Helper()
				put(t, map[string]string{"lib/lib.go": libHead + code + remove("Other", "x")})
				if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != want+matches {
					t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
				}
				if got := written(loadRecord(t).Violations); got != entries {
					t.Errorf("record\n%swant\n%s", got, entries)
				}
				commitAll(t)
			}
			step(remove("Second", "a"), lowered+"1 moved\n", other+"lib:Second@lib.go:govet/unusedresult 1\n")
			step(tc.now, tc.printed, strings.Replace(other+tc.entries, tc.entries+other, other+tc.entries, 1))
		})
	}
}

// A module that moved keeps its entries, so what the same change removed from it is
// in none of the directories that the code before had.
func TestBaselineUpdateAfterAMovedModule(t *testing.T) {
	recordedRepo(t, remove("A", "a")+remove("B", "b"), 2)
	if err := os.MkdirAll("services/svc", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go.mod", "app", "lib", ".golyze"} {
		git(t, "mv", name, "services/svc/"+name)
	}
	t.Chdir("services/svc")
	put(t, map[string]string{"lib/lib.go": libHead + remove("A", "a")})
	wantRun(t, "moved", 0, "1 recorded finding is gone; run: golyze baseline update\n0 findings (1 in the baseline not shown)\n")
	updates(t, 0, lowered+"1 fewer\n"+matches, "lib:A@lib.go:govet/unusedresult 1\n")
}

// Files that git tracks and the working tree does not have are not gone.
func TestBaselineUpdateInASparseCheckout(t *testing.T) {
	recordedRepo(t, remove("A", "a"), 1)
	put(t, map[string]string{"app/a.go": "package app\n\nimport \"errors\"\n" + remove("B", "b"), "app/b.go": "package app\n\nimport \"errors\"\n" + remove("C", "c")})
	const all = "app:B@a.go:govet/unusedresult 1\napp:C@b.go:govet/unusedresult 1\nlib:A@lib.go:govet/unusedresult 1\n"
	if got := updated(t, lowered+"2 more\n"); got != all {
		t.Fatalf("record\n%s", got)
	}
	commitAll(t)
	git(t, "update-index", "--skip-worktree", "lib/lib.go", "app/a.go")
	for _, name := range []string{"lib/lib.go", "app/a.go"} {
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	put(t, map[string]string{"app/app.go": "package app\n"})
	updates(t, 0, matches, all)
	// What is checked out is lowered as ever.
	put(t, map[string]string{"app/b.go": "package app\n"})
	updates(t, 0, lowered+"1 fewer\n"+matches, strings.Replace(all, "app:C@b.go:govet/unusedresult 1\n", "", 1))
}

// Without a configuration no rule runs, and one in .golyze/rules is off.
func TestBaselineUpdateWithoutAConfiguration(t *testing.T) {
	const rules = `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Decls[0].Pos(), "found")
	return nil, nil
}}}
`
	bin := goRuleModule(t, rules)
	updateWith(t, bin, "local/r: 1 more\n"+matches)
	want := written(loadRecord(t).Violations)
	if err := os.Rename(".golyze.yaml", "golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	updateWith(t, bin, matches)
	if got := written(loadRecord(t).Violations); got != want || want == "" {
		t.Errorf("record\n%swant\n%s", got, want)
	}
	if err := os.RemoveAll(filepath.Join(".golyze", "rules")); err != nil {
		t.Fatal(err)
	}
	updateWith(t, bin, "local/r: 1 dropped, since no rule has this ID\n"+matches)
}

// futureRule is a rule that another version of golyze can have.
const futureRule = "golyze/from-the-future"

func futureFile(entries string) map[string]string {
	return map[string]string{".golyze/baseline/" + futureRule + ".yaml": entries}
}

func keptFuture(n int) string {
	return futureRule + ": kept " + count(n, "recorded finding") + ", since golyze " + version() + " has no such rule; only if golyze removed the rule, delete .golyze/baseline/" + futureRule + ".yaml\n"
}

// An older golyze must not lose what a newer one recorded.
func TestBaselineUpdateKeepsWhatAnotherVersionRecorded(t *testing.T) {
	recordedRepo(t, remove("Old", "a", "b"), 2)
	put(t, futureFile("\"app:Run\": 1\n\"lib:Gone\": 2\n"))
	commitAll(t)
	const old, future = "lib:Old@lib.go:govet/unusedresult 2\n", "app:Run:" + futureRule + " 1\nlib:Gone:" + futureRule + " 2\n"
	updates(t, 0, keptFuture(3)+matches, future+old)
	put(t, map[string]string{"lib/lib.go": libHead + remove("Old", "a")})
	updates(t, 0, keptFuture(3)+lowered+"1 fewer\n"+matches, future+strings.Replace(old, "2", "1", 1))
	for args, n := range map[string]int{"--drop-off-rules": 3, "./app": 1} {
		if code, stdout, stderr := run("baseline", "update", "--base=HEAD", args); code != 0 || stdout != keptFuture(n)+matches {
			t.Errorf("%s: exit %d\n%s%s", args, code, stdout, stderr)
		}
	}
	// It names no command that would change nothing.
	if code, stdout, stderr := run("run"); code != 0 || strings.Contains(stdout, "gone") {
		t.Errorf("golyze run: exit %d\n%s%s", code, stdout, stderr)
	}
	if err := os.Remove(filepath.FromSlash(".golyze/baseline/" + futureRule + ".yaml")); err != nil {
		t.Fatal(err)
	}
	updates(t, 0, matches, strings.Replace(old, "2", "1", 1))
}

func TestBaselineUpdateAfterAConflictOfARuleOfAnotherVersion(t *testing.T) {
	recordedRepo(t, remove("Old", "a"), 1)
	git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
	git(t, "switch", "-q", "-c", "one")
	put(t, futureFile("\"app:Run\": 1\n"))
	commitAll(t)
	git(t, "switch", "-q", "-c", "two", "origin/main")
	put(t, futureFile("\"lib:Old\": 1\n"))
	commitAll(t)
	if err := gitFails("merge", "one"); err == nil {
		t.Fatal("no conflict")
	}
	before := tree(t)
	code, stdout, stderr := run("baseline", "update")
	if want := "cannot resolve the conflict, since golyze " + version() + " has no such rule"; code != 2 || stdout != "" || !strings.Contains(stderr, want) {
		t.Errorf("exit %d, stdout %q, stderr %q, want %q", code, stdout, stderr, want)
	}
	// The others do not name the command that refuses.
	for _, args := range [][]string{{"run"}, {"baseline"}, {"baseline", "update", "./app"}} {
		code, stdout, stderr := run(args...)
		if want := futureRule + ".yaml: the file has the conflict of a merge, and this golyze has no such rule: " + baseline.HowToResolveUnknown + "\n"; code != 2 || !strings.Contains(filepath.ToSlash(stderr), want) || strings.Contains(stdout+stderr, "golyze baseline update") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, want)
		}
	}
	if !maps.Equal(before, tree(t)) {
		t.Error("it changed files")
	}
	git(t, "rm", "-q", "-f", ".golyze/baseline/"+futureRule+".yaml")
	if code, stdout, stderr := run("baseline", "update"); code != 0 || stdout != matches {
		t.Errorf("without the file: exit %d\n%s%s", code, stdout, stderr)
	}
}

// At the root of a workspace without a go.mod, targets can cover whole modules.
func TestRunNamesBaselineUpdateAboveModules(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{
		".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "go.work": "go 1.27\n\nuse (\n\t./api\n\t./server\n)\n",
		"api/go.mod": "module example.com/api\n\ngo 1.27\n", "api/a.go": strings.Replace(removeA, "package m", "package api", 1),
		"server/go.mod": "module example.com/server\n\ngo 1.27\n", "server/s.go": strings.Replace(removeA, "package m", "package server", 1),
	})
	if code, stdout, stderr := update(t, "./api/...", "./server/..."); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	ownGit(t)
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"api/a.go": "package api\n\nfunc A() {}\n"})
	const gone = "2 recorded findings are gone; run: (cd 'api' && golyze baseline update)\n"
	wantRun(t, "both", 0, gone+"0 findings (2 in the baseline not shown)\n", "./api/...", "./server/...")
	wantRun(t, "the other", 0, "0 findings (2 in the baseline not shown)\n", "./server/...")
}
