package changed

import (
	"github.com/golyze/golyze/internal/lazyregexp"
	"slices"
	"strings"
)

// Head returns the commit that is checked out, and its branch, or "" without one.
func (r *Repo) Head() (commit, branch string) {
	commit, branch, _ = strings.Cut(r.tryAsk("rev-parse", "HEAD", "--symbolic-full-name", "HEAD"), "\n")
	if branch == "HEAD" {
		branch = ""
	}
	return commit, branch
}

// IsOtherBranch reports whether a revision is of another branch than the current one: its
// name, that of a tag, or the hash of the commit where the current branch left it. HEAD~1
// and other hashes can be commits of the current branch.
func (r *Repo) IsOtherBranch(rev string) bool {
	_, branch := r.Head()
	own := func(name string) bool {
		short, ok := strings.CutPrefix(branch, "refs/heads/")
		return ok && (name == branch || strings.HasPrefix(name, "refs/remotes/") && strings.HasSuffix(name, "/"+short))
	}
	name := r.tryAsk("rev-parse", "--verify", "--quiet", "--symbolic-full-name", "--end-of-options", rev)
	if strings.HasPrefix(name, "refs/heads/") || strings.HasPrefix(name, "refs/remotes/") || strings.HasPrefix(name, "refs/tags/") {
		return !own(name)
	}
	commit, _ := r.commit(rev)
	if !hash.Get().MatchString(rev) || !strings.HasPrefix(commit, rev) {
		return false
	}
	with := r.tryAsk("for-each-ref", "--format=%(refname)", "--contains="+commit, "--no-contains=HEAD", "refs/heads", "refs/remotes")
	return slices.ContainsFunc(strings.Fields(with), func(name string) bool {
		return !own(name) && r.tryAsk("merge-base", name, "HEAD") == commit
	})
}

var hash = lazyregexp.New("^[0-9a-f]{7,}$")

// IsAncestor reports whether a commit is in the history of another.
func (r *Repo) IsAncestor(old, of Reference) bool {
	_, err := r.git(call{}, "merge-base", "--is-ancestor", old.Commit, of.Commit)
	return err == nil
}
