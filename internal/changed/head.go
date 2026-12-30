package changed

import "strings"

// Head returns the commit that is checked out, and its branch, or "" without one.
func (r *Repo) Head() (commit, branch string) {
	commit, branch, _ = strings.Cut(r.ask("rev-parse", "HEAD", "--symbolic-full-name", "HEAD"), "\n")
	if branch == "HEAD" {
		branch = ""
	}
	return commit, branch
}

// IsAncestor reports whether a commit is in the history of another.
func (r *Repo) IsAncestor(old, of Reference) bool {
	_, err := r.git(call{}, "merge-base", "--is-ancestor", old.Commit, of.Commit)
	return err == nil
}
