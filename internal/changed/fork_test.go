package changed

import (
	"slices"
	"strings"
	"testing"
)

func TestIsOtherBranch(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	hash := r.ref.Commit
	r.run("tag", "v1")
	r.run("update-ref", "refs/remotes/origin/main", "HEAD")
	r.run("update-ref", "refs/remotes/origin/feature", "HEAD")
	r.run("checkout", "-q", "-b", "feature", "origin/main")
	want := func(where string, others, own []string) {
		t.Helper()
		for i, revs := range [][]string{others, own} {
			for _, rev := range revs {
				if got := r.IsOtherBranch(rev); got != (i == 0) {
					t.Errorf("%s: IsOtherBranch(%q) = %t", where, rev, got)
				}
			}
		}
	}
	none := []string{"HEAD", "HEAD~0", "@", hash, hash[:12], "missing", "--all"}
	want("on feature", []string{"main", "origin/main", "refs/heads/main", "v1"}, append([]string{"feature", "origin/feature"}, none...))
	r.run("checkout", "-q", "--detach")
	want("on no branch", []string{"main", "origin/main", "feature", "v1"}, none)

	// main left the hash too, and feature has two more commits.
	r.run("checkout", "-q", "main")
	r.write(map[string]string{"main.go": "1\n"})
	r.commit()
	r.run("checkout", "-q", "feature")
	r.write(map[string]string{"feature.go": "1\n"})
	r.commit()
	mine := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.run("update-ref", "refs/remotes/origin/feature", "HEAD")
	r.commit()
	want("where main left", []string{hash, hash[:12]}, []string{"HEAD~2", "HEAD~1", mine, mine[:12], "HEAD"})
}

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

	r.run("checkout", "-q", "--orphan", "other")
	r.run("commit", "-q", "-m", "other")
	for _, tc := range []struct{ what, a, b, want string }{
		{"two that parted", main, topic, base},
		{"one before the other", base, topic, base},
		{"two merge bases", "main", "topic", ""},
		{"no merge base", "main", "other", ""},
	} {
		if got, err := r.MergeBase(tc.a, tc.b); err != nil || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", tc.what, got, err, tc.want)
		}
	}
	if got, err := r.MergeBase("main", strings.Repeat("1", 40)); err == nil {
		t.Errorf("a commit that is not there: %q", got)
	}
}
