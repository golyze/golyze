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
