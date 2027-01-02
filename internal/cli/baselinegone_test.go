package cli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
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

var refusedByGit = regexp.MustCompile(`(?m)^\tgit rev-parse: fatal: detected dubious ownership .*\n(\t.*\n|\n)*`)

// When git refuses to say what it leaves out, as it does for the repository of another
// user in a container, a file that is not there may be left out.
func TestBaselineUpdateWhereGitDoesNotAnswer(t *testing.T) {
	recordedRepo(t, remove("A", "a"), 1)
	put(t, map[string]string{"app/app.go": "package app\n", "app/a.go": "package app\n\nimport \"errors\"\n" + remove("B", "b")})
	updated(t, lowered+"1 more\n")
	commitAll(t)
	git(t, "update-index", "--skip-worktree", "lib/lib.go")
	if err := os.Remove("lib/lib.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"app/a.go": "package app\n"})
	step := func(want, entries, left string) {
		t.Helper()
		wantOutput(t, func(out string) string { return refusedByGit.ReplaceAllString(out, "REASON\n") }, 0, want+matches, "baseline", "update")
		if got := written(loadRecord(t).Violations); got != entries {
			t.Errorf("record\n%swant\n%s", got, entries)
		}
		wantOutput(t, places, 0, left, "baseline")
	}
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	wantOutput(t, places, 0, "govet/unusedresult  1\n1 recorded finding is gone; run: golyze baseline update\n", "baseline")
	step(lowered+"1 fewer\n"+
		"kept 1 recorded finding in files that are not there, since git does not tell whether a sparse checkout leaves them out: lib/lib.go\n"+
		"REASON\nnext: make git work here, and run this command again\n",
		"lib:A@lib.go:govet/unusedresult 1\n", "govet/unusedresult  1\n")
	// Without a repository, nothing is left out of it.
	if err := os.Rename(".git", "git"); err != nil {
		t.Fatal(err)
	}
	step(lowered+"no recorded violations left\n", "", "no recorded violations\n")
}

// golyze run names what is gone by the same files, so that golyze baseline update clears
// each line about it.
func TestRunInASparseCheckout(t *testing.T) {
	recordedRepo(t, remove("Out", "a"), 1)
	in := func(code string) string { return "package app\n\nimport \"errors\"\n" + code }
	put(t, map[string]string{"app/app.go": "package app\n", "app/a.go": in(remove("In", "b"))})
	updated(t, lowered+"1 more\n")
	commitAll(t)
	git(t, "update-index", "--skip-worktree", "lib/lib.go")
	if err := os.Remove("lib/lib.go"); err != nil {
		t.Fatal(err)
	}
	const goneIn = "1 recorded finding is gone; run: golyze baseline update\n"
	for _, target := range []string{"./...", "work"} {
		wantRun(t, "nothing changed", 0, "0 findings (1 in the baseline not shown)\n", target)
		wantSinceHead(t, 0, "0 new since HEAD (1 existing not shown)\n", target)
	}
	put(t, map[string]string{"app/b.go": in(remove("New", "c"))})
	wantRun(t, "new code", 1, "app/b.go:6 govet/unusedresult\n1 finding (1 in the baseline not shown)\n")
	// A run without other changes sees what changed in git's index, both ways.
	put(t, map[string]string{"app/b.go": "package app\n"})
	wantRun(t, "left out", 0, "0 findings (1 in the baseline not shown)\n")
	git(t, "rm", "-q", "--cached", "--sparse", "lib/lib.go")
	wantRun(t, "gone from git", 0, goneIn+"0 findings (1 in the baseline not shown)\n")
	git(t, "reset", "-q", "--", "lib/lib.go")
	git(t, "update-index", "--skip-worktree", "lib/lib.go")
	wantRun(t, "back in git", 0, "0 findings (1 in the baseline not shown)\n")
	// What is really gone is named as ever, and not the other one.
	put(t, map[string]string{"app/a.go": "package app\n", "app/b.go": in(remove("Inner", "b") + remove("Out", "a"))})
	wantRun(t, "renamed", 1, "app/b.go:6 govet/unusedresult\n"+gone("In", "app/a.go")+"app/b.go:10 govet/unusedresult\n"+goneIn)
	git(t, "rm", "-q", "--cached", "--sparse", "lib/lib.go")
	put(t, map[string]string{"app/a.go": in(remove("In", "b")), "app/b.go": in(remove("Out", "a"))})
	wantRun(t, "moved out of a file that git removed", 1, "app/b.go:6 govet/unusedresult\n"+gone("Out", "lib/lib.go")+goneIn+"1 finding (1 in the baseline not shown)\n")
}

// Without a configuration no rule runs, and one in .golyze/rules is off.
func TestBaselineUpdateWithoutAConfiguration(t *testing.T) {
	module(t, map[string]string{
		"go.mod": goMod, ".golyze.yaml": "rules:\n  local/r: error\n", rulesFile: noCalls("r", "println"),
		"a.go": "package m\n\nfunc F() { println() }\n",
	})
	wantUpdate := func(want, entries string) {
		t.Helper()
		code, stdout, stderr := update(t)
		if got := written(loadRecord(t).Violations); code != 0 || stdout != want || got != entries {
			t.Errorf("exit %d\n%swant\n%srecord\n%swant\n%s%s", code, stdout, want, got, entries, stderr)
		}
	}
	const recorded = ".:F@a.go:local/r 1\n"
	wantUpdate("local/r: 1 more\n"+matches, recorded)
	if err := os.Rename(".golyze.yaml", "golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	wantUpdate(matches, recorded)
	removed(t, ".golyze/rules")
	wantUpdate("local/r: 1 dropped, since no rule has this ID\n"+matches, "")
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
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"api/a.go": "package api\n\nfunc A() {}\n"})
	const gone = "2 recorded findings are gone; run: (cd 'api' && golyze baseline update)\n"
	for _, targets := range [][]string{{"./api/...", "./server/..."}, {"api/...", "server/..."}, {filepath.Join(workingDir(t), "api") + "/...", "server/..."}} {
		wantRun(t, strings.Join(targets, " "), 0, gone+"0 findings (2 in the baseline not shown)\n", targets...)
	}
	wantRun(t, "by import path", 0, strings.Replace(gone, "update)", "update example.com/...)", 1)+"0 findings (2 in the baseline not shown)\n", "example.com/...")
	wantRun(t, "the other", 0, "0 findings (2 in the baseline not shown)\n", "./server/...")
}

// The target work covers all modules that the go.work names, and no other one.
func TestRunNamesBaselineUpdateForTheWorkspace(t *testing.T) {
	const (
		withRoot, withoutRoot = "go 1.27\n\nuse (\n\t.\n\t./api\n\t./server\n)\n", "go 1.27\n\nuse (\n\t./api\n\t./server\n)\n"
		here, inAPI           = "2 recorded findings are gone; run: golyze baseline update\n", "2 recorded findings are gone; run: (cd 'api' && golyze baseline update)\n"
	)
	files := map[string]string{".golyze.yaml": "rules:\n  govet/unusedresult: error\n"}
	for _, m := range []string{"api", "server", "tools"} {
		files[m+"/go.mod"] = "module example.com/" + m + "\n\ngo 1.27\n"
		files[m+"/a.go"] = strings.Replace(removeA, "package m", "package "+m, 1)
	}
	rooted := maps.Clone(files)
	rooted["go.mod"], rooted["a.go"] = goMod, removeA
	files["go.work"], rooted["go.work"] = withoutRoot, withRoot
	type wanted struct {
		dir, gowork, gone string
		left              int
	}
	for name, tc := range map[string]struct {
		files map[string]string
		runs  []wanted
	}{
		"no module at the root": {files, []wanted{
			{".", "", inAPI, 2},
			{"server", "", strings.Replace(inAPI, "'api'", "'../api'", 1), 2},
			{"api", "off", strings.Replace(here, "run: ", "run: GOWORK=off ", 1), 0},
			{"server", "off", "", 2},
		}},
		"a module at the root": {rooted, []wanted{
			{".", "", here + inAPI, 2},
			{"api", "", strings.Replace(inAPI, "'api'", "'..'", 1) + here, 2},
		}},
	} {
		t.Run(name, func(t *testing.T) {
			module(t, tc.files)
			top, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("GOWORK", "off")
			for _, m := range []string{".", "api", "server", "tools"} {
				if _, ok := tc.files[filepath.ToSlash(filepath.Join(m, "go.mod"))]; !ok {
					continue
				}
				t.Chdir(filepath.Join(top, m))
				if code, stdout, stderr := update(t); code != 0 {
					t.Fatalf("%s: exit %d\n%s%s", m, code, stdout, stderr)
				}
			}
			t.Chdir(top)
			git(t, "init", "-q")
			commitAll(t)
			fixed := map[string]string{"api/a.go": "package api\n\nfunc A() {}\n", "tools/a.go": "package tools\n\nfunc A() {}\n"}
			if _, ok := tc.files["go.mod"]; ok {
				fixed["a.go"] = "package m\n\nfunc A() {}\n"
			}
			put(t, fixed)
			for _, w := range tc.runs {
				t.Chdir(filepath.Join(top, w.dir))
				t.Setenv("GOWORK", w.gowork)
				last := ""
				if w.left > 0 {
					last = fmt.Sprintf("0 findings (%d in the baseline not shown)\n", w.left)
				}
				wantRun(t, w.dir, 0, w.gone+last, "work")
				wantSinceHead(t, 0, w.gone+fmt.Sprintf("0 new since HEAD (%d existing not shown)\n", w.left), "work")
			}
		})
	}
}

// golyze takes work for a directory when there is one, which is not the whole module.
func TestRunOfADirectoryNamedWork(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  govet/unusedresult: error\n", "a.go": removeA, "work/w.go": "package work\n"})
	if code, stdout, stderr := update(t); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"a.go": "package m\n\nfunc A() {}\n"})
	wantRun(t, "the directory", 0, "", "work")
	wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "work")
	wantRun(t, "the module", 0, "2 recorded findings are gone; run: golyze baseline update\n", "./...")
}

// A record that is not checked out is not an empty one: golyze baseline update would write
// one with the findings of the files that are there alone.
func TestRecordLeftOutOfASparseCheckout(t *testing.T) {
	recordedRepo(t, remove("A", "a"), 1)
	put(t, map[string]string{"app/app.go": "package app\n", "app/a.go": "package app\n\nimport \"errors\"\n" + remove("B", "b")})
	updated(t, lowered+"1 more\n")
	commitAll(t)
	const leftOut = "golyze: git has %s, which the working tree leaves out, as in a sparse checkout, so the recorded findings are not known here: run %s\n"
	top := fmt.Sprintf(leftOut, ".golyze/baseline/govet/unusedresult.yaml", "git sparse-checkout add .golyze")
	refuses := func(want string) {
		t.Helper()
		for _, command := range [][]string{{"baseline", "update"}, {"baseline", "update", "--base=HEAD", "--rules=govet/unusedresult"}, {"baseline"}} {
			if code, stdout, stderr := run(command...); code != 2 || stdout != "" || stderr != want {
				t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", command, code, stdout, stderr, want)
			}
		}
	}
	git(t, "sparse-checkout", "set", "--cone", "app")
	refuses(top)
	wantRun(t, "without the record", 1, "app/a.go:6 govet/unusedresult\n"+top)
	git(t, "sparse-checkout", "add", ".golyze")
	const all = "app:B@a.go:govet/unusedresult 1\nlib:A@lib.go:govet/unusedresult 1\n"
	updates(t, 0, matches, all)
	wantRun(t, "with the record", 0, "0 findings (1 in the baseline not shown)\n")

	// One file of the record, and a linked working tree.
	linked := filepath.Join(t.TempDir(), "linked")
	git(t, "worktree", "add", "-q", "--detach", linked)
	t.Chdir(linked)
	wantRun(t, "a linked working tree", 0, "0 findings (1 in the baseline not shown)\n")
	git(t, "sparse-checkout", "set", "--no-cone", "/*", "!/.golyze/baseline/govet/")
	refuses(top)
	wantRun(t, "without the record in a linked working tree", 1, "app/a.go:6 govet/unusedresult\nlib/lib.go:8 govet/unusedresult\n"+top)
	t.Chdir("app")
	below := fmt.Sprintf(leftOut, "../.golyze/baseline/govet/unusedresult.yaml", "git -C .. sparse-checkout add .golyze")
	refuses(below)
	wantRun(t, "without the record below the top of the module", 1, "a.go:6 govet/unusedresult\n"+below, ".")

	module(t, map[string]string{"mod/go.mod": goMod, "mod/.golyze.yaml": dropped, "mod/p/a.go": removeA})
	git(t, "init", "-q", "-b", "main")
	commitAll(t)
	t.Chdir("mod")
	succeed(t, "baseline", "update")
	commitAll(t)
	git(t, "sparse-checkout", "set", "--cone", "p")
	wantRun(t, "without the record of a module below the top", 1, "p/a.go:6 govet/unusedresult\np/a.go:7 govet/unusedresult\n"+
		fmt.Sprintf(leftOut, ".golyze/baseline/govet/unusedresult.yaml", "git -C .. sparse-checkout add mod/.golyze"))
}
