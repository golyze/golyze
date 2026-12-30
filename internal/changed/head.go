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

// MergeBase returns where the current branch left the history of ref, when it does not have
// ref itself. A commit that is being merged counts as merged.
func (r *Repo) MergeBase(ref Reference) (base Reference, behind bool) {
	merged, err := r.merging()
	if err != nil {
		return Reference{}, false
	}
	for _, c := range append(merged, "HEAD") {
		if r.IsAncestor(ref, Reference{Commit: c}) {
			return Reference{}, false
		}
	}
	// None is found in a clone without the history, where golyze cannot tell.
	c := r.ask(append([]string{"merge-base", ref.Commit, "HEAD"}, merged...)...)
	return Reference{Commit: c, Name: c}, c != ""
}

// IsAncestor reports whether a commit is in the history of another.
func (r *Repo) IsAncestor(old, of Reference) bool {
	_, err := r.git(call{}, "merge-base", "--is-ancestor", old.Commit, of.Commit)
	return err == nil
}
