package changed

import (
	"fmt"
	"strconv"
	"strings"
)

// Fork is where a change started that lacks commits of a revision.
type Fork struct {
	Reference
	// Lacks is how many commits of the revision the change does not have.
	Lacks int
	// change has the current commit and those of a merge in progress.
	change []string
}

// Heads returns the commits that the next one will have as its parents: the current one
// and those of a merge in progress.
func (r *Repo) Heads() ([]string, error) {
	merged, err := r.merging()
	return append([]string{"HEAD"}, merged...), err
}

// Sides returns Heads and, in a rebase, the commit that it stopped at, which has what
// the commits before it recorded also when a conflict kept that from getting to HEAD.
func (r *Repo) Sides() ([]string, error) {
	sides, err := r.Heads()
	if err != nil {
		return nil, err
	}
	if rebasing, err := r.rebasing(); err != nil || !rebasing {
		return sides, err
	}
	stopped, err := r.ask("rev-parse", "--verify", "--quiet", "REBASE_HEAD")
	if err != nil || stopped == "" {
		return sides, err
	}
	return append(sides, stopped), nil
}

// MergeBase returns the commit where two others parted, or "" when there is none or several.
func (r *Repo) MergeBase(a, b string) (string, error) {
	found, err := r.ask("merge-base", "--all", a, b)
	if bases := strings.Fields(found); len(bases) == 1 {
		return bases[0], nil
	}
	return "", err
}

// Fork returns the merge base of ref with the current commit and with those of a merge in
// progress. It returns nil when the change has all of ref, and when there is no merge base
// or several: from one of several, what the other had would look like the change's own.
func (r *Repo) Fork(ref Reference) (*Fork, error) {
	change, err := r.Heads()
	if err != nil {
		return nil, err
	}
	found, err := r.ask(append([]string{"merge-base", "--all", ref.Commit}, change...)...)
	if err != nil {
		return nil, err
	}
	bases := strings.Fields(found)
	if len(bases) != 1 || bases[0] == ref.Commit {
		return nil, nil
	}
	out, err := r.git(call{}, append([]string{"rev-list", "--count", ref.Commit, "--not"}, change...)...)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return nil, fmt.Errorf("git rev-list: unexpected output %q", out)
	}
	return &Fork{Reference{Commit: bases[0], Name: bases[0]}, n, change}, nil
}
