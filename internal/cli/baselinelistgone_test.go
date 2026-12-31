package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// Whoever pays off old findings must not take it that none are left while the record has
// some of code that is somewhere else now.
func TestBaselineTellsOfWhatIsGone(t *testing.T) {
	want := func(t *testing.T, want string, args ...string) {
		t.Helper()
		if code, stdout, stderr := run(append([]string{"baseline"}, args...)...); code != 0 || stdout != want || stderr != "" {
			t.Errorf("%q: exit %d\n%swant\n%sstderr: %s", args, code, stdout, want, stderr)
		}
	}
	const rule, gone = "govet/unusedresult", "1 recorded finding is gone; run: golyze baseline update"

	t.Run("a renamed file", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		renameTo(t, "lib/lib.go", "lib/new.go")
		want(t, gone+"\n")
		want(t, gone+"\n", "--findings")
		want(t, gone+" --rules "+rule+"\n", "--rules", rule)
		want(t, "no recorded violations\n", "--rules", "govet/assign")
		updates(t, 0, lowered+"1 moved\n"+matches, "lib:A@new.go:govet/unusedresult 1\n")
		want(t, rule+"  1\n")
	})
	t.Run("a renamed directory", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		put(t, map[string]string{"app/app.go": "package app\n"})
		renameTo(t, "lib", "new")
		want(t, gone+"\n", "./new")
		want(t, gone+"\n", "./app")
	})
	t.Run("a file of another build", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		t.Setenv("GOOS", "windows")
		renameTo(t, "lib/lib.go", "lib/new_windows.go")
		want(t, "1 recorded finding is gone; run: GOOS=windows golyze baseline update\n")
	})
	t.Run("one of two", func(t *testing.T) {
		recordedRepo(t, remove("A", "a")+remove("B", "b"), 2)
		put(t, map[string]string{"lib/lib.go": libHead + remove("A", "a")})
		want(t, rule+"  1\n"+gone+"\n")
	})
	t.Run("in code that the change did not edit", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		put(t, map[string]string{"lib/lib.go": libHead})
		commitAll(t)
		git(t, "update-ref", "refs/remotes/origin/main", "HEAD")
		put(t, map[string]string{"app/more.go": "package app\n"})
		want(t, "1 recorded finding is gone from code that this change did not edit, so golyze baseline update keeps it; there is nothing to do\n")
	})
	t.Run("without git", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		if err := os.RemoveAll(".git"); err != nil {
			t.Fatal(err)
		}
		put(t, map[string]string{"lib/lib.go": libHead})
		want(t, gone+"\n")
	})
	t.Run("only left out of the working tree", func(t *testing.T) {
		recordedRepo(t, remove("A", "a"), 1)
		put(t, map[string]string{"lib/more.go": "package lib\n", "app/app.go": "package app\n"})
		commitAll(t)
		git(t, "update-index", "--skip-worktree", "lib/lib.go")
		if err := os.Remove("lib/lib.go"); err != nil {
			t.Fatal(err)
		}
		want(t, rule+"  1\n")
		want(t, "0 recorded findings; 1 more in the record, in code that this run did not check\n", "--findings", "./lib")
	})
	t.Run("an import path in another module", func(t *testing.T) {
		const p = "package p\n\nimport \"errors\"\n\nfunc F() { errors.New(\"a\") }\n"
		repository(t, map[string]string{
			"go.work": "go 1.27\n\nuse (\n\t./one\n\t./two\n)\n", ".golyze.yaml": dropped, "one/go.mod": "module example.com/one\n\ngo 1.27\n", "one/one.go": "package one\n",
			"two/go.mod": "module example.com/two\n\ngo 1.27\n", "two/p/p.go": p, "two/q/q.go": p,
		})
		if code, stdout, stderr := run("baseline", "update", "work"); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		commitAll(t)
		t.Chdir("one")
		want(t, rule+"  1\n", "example.com/two/p")
		renameTo(t, filepath.Join("..", "two", "p"), filepath.Join("..", "two", "new"))
		want(t, "1 recorded finding is gone; run: (cd '../two' && golyze baseline update)\n", "example.com/two/new")
	})
}
