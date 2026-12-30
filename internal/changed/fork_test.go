package changed

import (
	"slices"
	"strings"
	"testing"
)

func TestFork(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	base := r.ref.Commit
	commitOn := func(branch string) string {
		t.Helper()
		r.run("checkout", "-q", branch)
		r.run("commit", "-q", "--allow-empty", "-m", "on "+branch)
		return strings.TrimSpace(r.run("rev-parse", "HEAD"))
	}
	fork := func(what, commit string, lacks int) {
		t.Helper()
		f, err := r.Fork(r.reference("main"))
		if err != nil || (f == nil) != (commit == "") || f != nil && (f.Commit != commit || f.Lacks != lacks) {
			t.Errorf("%s: %+v, %v, want %s and %d", what, f, err, commit, lacks)
		}
	}
	fork("at main", "", 0)
	r.run("branch", "topic")
	commitOn("topic")
	fork("ahead of main", "", 0)
	commitOn("main")
	main := commitOn("main")
	topic := commitOn("topic")
	fork("behind main", base, 2)
	r.run("merge", "-q", "--no-ff", "--no-commit", "main")
	fork("merging main", "", 0)
	r.run("commit", "-q", "-m", "merge")
	fork("with main merged", "", 0)
	r.run("checkout", "-q", "main")
	r.run("merge", "-q", "--no-ff", "-m", "merge", topic)
	r.run("checkout", "-q", "topic")
	if got := strings.Fields(r.run("merge-base", "--all", "main", "topic")); len(got) != 2 || !slices.Contains(got, main) {
		t.Fatalf("merge bases: %v", got)
	}
	fork("with two merge bases", "", 0)
}
