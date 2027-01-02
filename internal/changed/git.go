// Package changed compares a working tree with an earlier revision of it:
// it finds the revision, makes the files as they were at it, and tells the
// findings that the change between the two added from the ones that were
// there before.
package changed

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lazyregexp"
	"github.com/golyze/golyze/internal/tempdir"
)

// Repo is the git repository of a working tree.
type Repo struct {
	// Root is the working tree's top directory, symbolic links resolved.
	Root   string
	gitDir string
	// typed is the working tree's top as the caller's directory spells it,
	// which can differ in case.
	typed string
	// flag is what a user gives a revision with, for messages.
	flag string
	// names are those of spelled, nil where a file has one name.
	names     *gitNames
	namesOnce sync.Once
	links     func() linkedNames
}

// Reference is the revision a change is compared with.
type Reference struct {
	Commit string
	// Name is what to call it: the branch the merge base was taken with, or
	// the revision as given.
	Name string
}

// ReferenceError says why there is nothing to compare with, and what the
// caller can do about it.
type ReferenceError struct{ Msg string }

func (e *ReferenceError) Error() string { return e.Msg }

func refErrorf(format string, args ...any) error {
	return &ReferenceError{fmt.Sprintf(format, args...)}
}

// Open finds the repository dir is in, for golyze run --new.
func Open(dir string) (*Repo, error) {
	return open(dir, "--new needs git: %v", "--new compares with a git revision, and git finds no working tree here: %v")
}

// OpenForBase is Open for a command that takes the revision with --base.
func OpenForBase(dir string) (*Repo, error) {
	r, err := open(dir, "comparing with the code before the change needs git: %v", "git finds no working tree here, and so no code before the change: %v")
	if r != nil {
		r.flag = "--base"
	}
	return r, err
}

// open is Open with what to say without git and outside of a repository.
func open(dir, noGit, noTree string) (*Repo, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, refErrorf(noGit, err)
	}
	r := &Repo{Root: dir, flag: "--new"}
	out, err := r.git(call{}, "rev-parse", "--show-toplevel", "--absolute-git-dir")
	if err != nil {
		return nil, refErrorf(noTree, err)
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != 2 {
		return nil, fmt.Errorf("git rev-parse: unexpected output %q", out)
	}
	r.gitDir = filepath.FromSlash(lines[1])
	if r.Root, err = filepath.EvalSymlinks(filepath.FromSlash(lines[0])); err != nil {
		return nil, err
	}
	if _, ok := relTo(r.Root, dir); !ok {
		r.typed = sameDir(dir, r.Root)
	}
	r.links = sync.OnceValue(func() linkedNames { return linkedNamesIn(r.Root, goWork(dir)) })
	return r, nil
}

// sameDir returns the directory above dir, or dir itself, that is top.
func sameDir(dir, top string) string {
	want, err := os.Stat(top)
	if err != nil {
		return ""
	}
	for {
		if fi, err := os.Stat(dir); err == nil && os.SameFile(fi, want) {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// call is what a git command gets besides its arguments.
type call struct {
	env   []string
	stdin io.Reader
	files []*os.File // more that it inherits
	// config are -c options, which go before the command.
	config []string
}

// git runs a git command in the working tree. The settings keep it from
// running hooks, whether files or settings define them, from starting a file
// system monitor, from taking a directory that is part of the repository for
// a git directory, whose settings can name commands, and from writing next to
// the repository's index. Those of git log keep what a user has it print in
// addition, such as signatures, out of what golyze reads.
func (r *Repo) git(c call, args ...string) ([]byte, error) {
	cmd := r.command(c, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = &failure{msg, err}
		}
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return stdout.Bytes(), nil
}

// failure is a git command that failed, with what it printed as the message.
type failure struct {
	msg string
	err error
}

func (e *failure) Error() string { return e.msg }
func (e *failure) Unwrap() error { return e.err }

// command is the one that git runs.
func (r *Repo) command(c call, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "hook.post-index-change.enabled=false", "-c", "core.fsmonitor=false", "-c", "core.splitIndex=false", "-c", "safe.bareRepository=explicit", "-c", "diff.renameLimit=1000",
		"-c", "log.showSignature=false", "-c", "log.follow=false", "-c", "log.diffMerges=first-parent"}, slices.Concat(c.config, args)...)...)
	cmd.Dir = r.Root
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "GIT_OPTIONAL_LOCKS=0",
		// It wins over --unified, and lines of context count as edited.
		"GIT_DIFF_OPTS=",
		"GIT_LITERAL_PATHSPECS=0", "GIT_GLOB_PATHSPECS=0", "GIT_NOGLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
	if r.gitDir != "" {
		// A hook's environment can name both relative to its directory.
		cmd.Env = append(cmd.Env, "GIT_DIR="+r.gitDir, "GIT_WORK_TREE="+r.Root)
	}
	cmd.Env = append(cmd.Env, c.env...)
	cmd.Stdin, cmd.ExtraFiles = c.stdin, c.files
	return cmd
}

// ask returns the answer of a git command, "" when git says that there is none, with exit
// code 1. Any other failure is an error: taken for a no, it can change what is compared.
func (r *Repo) ask(args ...string) (string, error) {
	out, err := r.git(call{}, args...)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// tryAsk is ask for what golyze can do without, such as for a message: a failure is no
// answer too.
func (r *Repo) tryAsk(args ...string) string {
	answer, _ := r.ask(args...)
	return answer
}

// commit returns the commit that rev names, or "".
func (r *Repo) commit(rev string) (string, error) {
	// After ":/", git takes all that follows as the text of a commit message to search
	// for, and it finds only commits.
	if !strings.HasPrefix(rev, ":/") {
		rev += "^{commit}"
	}
	c, err := r.ask("rev-parse", "--verify", "--quiet", "--end-of-options", rev)
	if strings.HasPrefix(c, "^") {
		return "", nil // rev excludes a commit
	}
	return c, err
}

// IsRevision reports whether rev names a commit, as far as git can tell: it also fails
// for a word of the user, such as HEAD@{9} without so many entries.
func (r *Repo) IsRevision(rev string) bool {
	c, _ := r.commit(rev)
	return c != ""
}

// ErrNoRemote is what Reference returns for a repository that has no remote, whose
// default branch the change would start from.
var ErrNoRemote = errors.New("this repository has no remote")

type noRemote struct{ *ReferenceError }

func (e noRemote) Unwrap() []error { return []error{e.ReferenceError, ErrNoRemote} }

// Reference returns the commit rev names, or without rev the merge base with
// the remote's default branch. While a merge is not committed yet, it is the one
// that the merge commit will have, so that what either side has from the default
// branch is no part of the change.
func (r *Repo) Reference(rev string) (Reference, error) {
	ref, err := r.resolve(rev)
	if _, ok := errors.AsType[*ReferenceError](err); ok && r.empty() {
		instead := "commit the code first, then pass --base=HEAD"
		if r.flag == "--new" {
			instead = "run golyze run without --new, or commit first and pass --new=HEAD"
		}
		return Reference{}, refErrorf("this repository has no commit yet, so there is nothing to compare with: %s", instead)
	}
	return ref, err
}

// empty reports whether no branch, tag or HEAD has a commit.
func (r *Repo) empty() bool {
	if r.IsRevision("HEAD") {
		return false
	}
	out, err := r.git(call{}, "rev-list", "--all", "--max-count=1")
	return err == nil && len(out) == 0
}

const fetchHistory = "fetch the history first (in GitHub Actions, set fetch-depth: 0 for actions/checkout)"

// fetchOthers returns the command that brings all branches of a remote into a clone that is
// set to fetch only some, as git clone --depth 1 sets it, and "" in any other clone. No
// other git fetch brings the default branch there, and git remote set-head needs it.
func (r *Repo) fetchOthers(remote string) string {
	refspecs := strings.Fields(r.tryAsk("config", "--get-all", "remote."+remote+".fetch"))
	all := func(refspec string) bool {
		from, _, _ := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
		return from == "refs/heads/*" || from == "refs/*"
	}
	if len(refspecs) == 0 || slices.ContainsFunc(refspecs, all) {
		return ""
	}
	fetch := escape.NewCommand("git", "fetch")
	if r.tryAsk("rev-parse", "--is-shallow-repository") == "true" {
		fetch = fetch.Words("--unshallow") // an error in a clone with all of its history
	}
	return escape.NewCommand("git", "remote", "set-branches", remote, "*").Raw() + " && " + fetch.Words(remote).Raw()
}

// resolve is Reference for a repository that can have commits.
func (r *Repo) resolve(rev string) (Reference, error) {
	if rev != "" {
		c, err := r.commit(rev)
		if err != nil || c == "" {
			return Reference{}, r.unknown(rev)
		}
		return Reference{Commit: c, Name: rev}, r.related(c, rev)
	}
	remote, err := r.remote()
	if err != nil {
		return Reference{}, err
	}
	name, err := r.defaultBranch(remote)
	if err != nil {
		return Reference{}, err
	}
	if name == "" {
		if fetch := r.fetchOthers(remote); fetch != "" {
			return Reference{}, refErrorf("%s cannot find the default branch of the remote %q, since this clone does not fetch all of its branches: run %s, or pass %[1]s=REV", r.flag, remote, fetch)
		}
	}
	if name == "" && r.hasOther(remote) {
		return Reference{}, refErrorf("%s cannot tell which branch of the remote %q is its default branch: run git remote set-head %s --auto, or pass %[1]s=%[2]s/<branch>", r.flag, remote, remote)
	}
	if name == "" {
		return Reference{}, refErrorf("%s cannot find the default branch of the remote %q in this clone: %s, or pass %[1]s=REV", r.flag, remote, fetchHistory)
	}
	merged, err := r.merging()
	if err != nil {
		return Reference{}, err
	}
	// git takes the arguments after the first as merged with each other.
	base, err := r.ask(append([]string{"merge-base", "refs/remotes/" + name, "HEAD"}, merged...)...)
	if err != nil {
		return Reference{}, err
	}
	if base == "" {
		return Reference{}, refErrorf("%s finds no merge base of HEAD and %s in this clone: %s, or pass %[1]s=REV", r.flag, name, fetchHistory)
	}
	return Reference{Commit: base, Name: name}, nil
}

// related returns an error when a shallow clone lacks the commits that say where the change
// and rev parted. Findings that only rev added would then pass for the old form of new ones.
// In a whole clone, the two have nothing in common, and fetching would not help.
func (r *Repo) related(commit, rev string) error {
	shallow, err := r.ask("rev-parse", "--is-shallow-repository")
	if err != nil || shallow != "true" || !r.IsRevision("HEAD") {
		return err
	}
	change, err := r.Heads()
	if err != nil {
		return err
	}
	base, err := r.ask(append([]string{"merge-base", commit}, change...)...)
	if err != nil || base != "" {
		return err
	}
	for _, head := range change {
		// Everything else in git takes the first commit of a shallow clone for one without
		// parents. CI often has just the merge commit and the branch it goes into.
		raw, err := r.git(call{}, "cat-file", "commit", head)
		if err != nil {
			return err
		}
		header, _, _ := strings.Cut(string(raw), "\n\n")
		if slices.Contains(strings.Split(header, "\n"), "parent "+commit) {
			return nil
		}
	}
	fetch := "git fetch --unshallow"
	if remote, err := r.remote(); err == nil {
		fetch = cmp.Or(r.fetchOthers(remote), escape.NewCommand("git", "fetch", "--unshallow").Words(remote).Raw())
	}
	return refErrorf("%s=%s: this shallow clone does not have the commit where HEAD and that revision parted, so new findings could pass for old ones: run %s (in GitHub Actions, set fetch-depth: 0 for actions/checkout)", r.flag, rev, fetch)
}

// unknown says what to do about a revision that names no commit here.
func (r *Repo) unknown(rev string) error {
	id := fullID.Get().MatchString(rev)
	if id && strings.Trim(rev, "0") == "" {
		return refErrorf("%s=%s: the all-zero ID names no commit, as there is none before the first push of a branch: %s", r.flag, rev, r.withoutRevision())
	}
	remote, err := r.remote()
	if !id || err != nil || r.tryAsk("rev-parse", "--is-shallow-repository") != "false" {
		how := fetchHistory
		if err == nil {
			if fetch := r.fetchOthers(remote); fetch != "" {
				how = "run " + fetch
			}
		}
		return refErrorf("%s=%s: unknown revision; if it exists elsewhere, %s", r.flag, rev, how)
	}
	// No branch has the commit before a force push, so fetching the whole history does
	// not bring it.
	return refErrorf("%s=%s: this clone does not have that commit: run git fetch %s %[2]s first, or pass another commit if the remote does not have it either", r.flag, rev, remote)
}

// fullID matches the whole name of an object, in either of git's hash functions.
var fullID = lazyregexp.New("^([0-9a-f]{40}|[0-9a-f]{64})$")

// withoutRevision says what to do when there is no revision to pass.
func (r *Repo) withoutRevision() string {
	if r.flag == "--base" {
		return "leave out --base"
	}
	ref, err := r.resolve("")
	head, _ := r.commit("HEAD")
	switch {
	case errors.Is(err, ErrNoRemote), err == nil && ref.Commit == head:
		// --new alone would find nothing to compare, and check nothing.
		return "run golyze run without --new, which checks all of the code"
	case err != nil:
		return "pass --new without a revision, to compare with the remote's default branch"
	}
	return "pass --new without a revision, to compare with the merge base with " + ref.Name
}

// merging returns the commits of a merge that is not committed yet. git has one
// MERGE_HEAD per working tree, and rev-parse reads only its first line, which
// leaves out the rest of an octopus merge.
func (r *Repo) merging() ([]string, error) {
	file, err := r.gitPath("MERGE_HEAD")
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for line := range strings.FieldsSeq(string(data)) {
		// A merged tag is named by its own object.
		c, err := r.commit(line)
		if err != nil {
			return nil, err
		}
		if c != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

// CherryPicking reports whether a cherry-pick is not committed yet. In a rebase, which
// picks commits too, HEAD is only a part of the change. CHERRY_PICK_HEAD is no file in a
// repository with reftable.
func (r *Repo) CherryPicking() (bool, error) {
	picked, err := r.ask("rev-parse", "--verify", "--quiet", "CHERRY_PICK_HEAD")
	if err != nil || picked == "" {
		return false, err
	}
	rebasing, err := r.rebasing()
	return err == nil && !rebasing, err
}

func (r *Repo) rebasing() (bool, error) {
	for _, name := range []string{"rebase-merge", "rebase-apply"} {
		file, err := r.gitPath(name)
		if err != nil {
			return false, err
		}
		if _, err = os.Stat(file); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// gitPath returns where git keeps name for this working tree.
func (r *Repo) gitPath(name string) (string, error) {
	out, err := r.git(call{}, "rev-parse", "--git-path", name)
	if err != nil {
		return "", err
	}
	path := filepath.FromSlash(strings.TrimSuffix(string(out), "\n"))
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.Root, path)
	}
	return path, nil
}

// remote returns origin, or the only remote, or the one the current branch
// follows.
func (r *Repo) remote() (string, error) {
	names, err := r.ask("remote")
	if err != nil {
		return "", err
	}
	remotes := strings.Fields(names)
	switch {
	case slices.Contains(remotes, "origin"):
		return "origin", nil
	case len(remotes) == 1:
		return remotes[0], nil
	case len(remotes) == 0:
		return "", noRemote{&ReferenceError{r.flag + " compares with the merge base with the remote's default branch, and this repository has no remote: pass " + r.flag + "=REV"}}
	}
	if name := r.tryAsk("config", "branch."+r.tryAsk("symbolic-ref", "--quiet", "--short", "HEAD")+".remote"); slices.Contains(remotes, name) {
		return name, nil
	}
	return "", refErrorf("%s cannot tell which of the remotes %s to compare with: pass %[1]s=REV", r.flag, strings.Join(remotes, ", "))
}

// defaultBranch returns the remote's default branch, such as origin/main. A
// repository that was not cloned with git clone, as in GitHub Actions, has
// no record of it; asking the remote would need the network.
func (r *Repo) defaultBranch(remote string) (string, error) {
	head, err := r.ask("symbolic-ref", "--quiet", "refs/remotes/"+remote+"/HEAD")
	if err != nil {
		return "", err
	}
	candidates := []string{remote + "/main", remote + "/master"}
	if ref, ok := strings.CutPrefix(head, "refs/remotes/"); ok {
		candidates = slices.Insert(candidates, 0, ref)
	}
	for _, name := range candidates {
		c, err := r.commit("refs/remotes/" + name)
		if err != nil {
			return "", err
		}
		if c != "" {
			return name, nil
		}
	}
	return "", nil
}

// hasOther reports whether the clone has the history of a branch of the remote
// other than the current one, so that only the name of the default branch is missing.
func (r *Repo) hasOther(remote string) bool {
	if r.tryAsk("rev-parse", "--is-shallow-repository") != "false" {
		return false
	}
	current := r.tryAsk("symbolic-ref", "--quiet", "--short", "HEAD")
	refs := strings.Fields(r.tryAsk("for-each-ref", "--format=%(refname:lstrip=3)", "refs/remotes/"+remote+"/"))
	return slices.ContainsFunc(refs, func(b string) bool { return b != current && b != "HEAD" })
}

// goFiles are the files whose lines findings are about, assembly included.
var goFiles = []string{"*.go", "*go.mod", "*.s"}

// Diff compares the Go and assembly files and the go.mod of the working tree
// with ref, uncommitted and untracked files included. A file that only commits of ref
// added, which the change lacks, is not taken for the old name of a similar one.
func (r *Repo) Diff(ref Reference) (*Diff, error) {
	d, err := r.diffTree(ref)
	if err != nil {
		return nil, err
	}
	d.apart = &divergence{repo: r, ref: ref}
	return d, d.apart.forget(d)
}

// diffTree is Diff with every rename that git finds.
func (r *Repo) diffTree(ref Reference) (*Diff, error) {
	files, err := r.git(call{}, append([]string{"ls-files", "-v", "-z", "--cached", "--others", "--exclude-standard", "--"}, goFiles...)...)
	if err != nil {
		return nil, err
	}
	c, remove, err := r.ownIndex()
	if err != nil {
		return nil, err
	}
	defer remove()
	// git diff sees a new file, and what was renamed to it, only when the
	// index names it.
	// git add --intent-to-add would write an object to the repository.
	var untracked bytes.Buffer
	var hidden []string
	for entry := range strings.SplitSeq(string(files), "\x00") {
		tag, name, _ := strings.Cut(entry, " ")
		switch {
		case tag == "?":
			// In a directory that git has under another spelling, it is with the others.
			fmt.Fprintf(&untracked, "100644 %s 0\t%s\x00", emptyBlob(ref.Commit), r.spelled(name))
		case tag == "S" || tag != strings.ToUpper(tag):
			hidden = append(hidden, name)
		}
	}
	if untracked.Len() > 0 {
		if _, err := r.git(call{env: c.env, stdin: &untracked}, "update-index", "-z", "--index-info"); err != nil {
			return nil, err
		}
	}
	if err := r.unhide(c, hidden); err != nil {
		return nil, err
	}
	return r.diff(c, ref.Commit)
}

// unhide makes git look at files of the index of a call that the user told it to take for
// unchanged, by --assume-unchanged or --skip-worktree. The run lints them as they are. One
// that is not there is left out of a sparse checkout.
func (r *Repo) unhide(c call, names []string) error {
	names = slices.DeleteFunc(names, func(name string) bool {
		_, err := os.Lstat(r.path(name))
		return err != nil
	})
	if len(names) == 0 {
		return nil
	}
	for _, flag := range []string{"--no-assume-unchanged", "--no-skip-worktree"} { // git takes one at a time
		list := strings.NewReader(strings.Join(names, "\x00") + "\x00")
		if _, err := r.git(call{env: c.env, stdin: list}, "update-index", flag, "-z", "--stdin"); err != nil {
			return err
		}
	}
	return nil
}

// diff compares a commit with the working tree, or with another commit.
func (r *Repo) diff(c call, commits ...string) (*Diff, error) {
	// The algorithm decides which of two swapped functions counts as edited, so that of
	// the user's settings would let the same change pass here and fail in CI.
	args := slices.Concat([]string{"diff", "--raw", "--patch", "-z", "--find-renames", "--unified=0", "--inter-hunk-context=0",
		"--diff-algorithm=default", "--indent-heuristic",
		"--src-prefix=a/", "--dst-prefix=b/", "--no-ext-diff", "--no-textconv", "--no-color", "--text", "--no-relative", "--ignore-submodules=all"}, commits, []string{"--"}, goFiles)
	out, err := r.git(c, args...)
	if err != nil {
		return nil, err
	}
	return parseDiff(out)
}

// Unchanged reports whether no file that git tracks or would add differs from
// ref. It is false when git cannot tell. Submodules are left out, as the
// comparison leaves them.
func (r *Repo) Unchanged(ref Reference) bool {
	untracked, err := r.git(call{}, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil || len(untracked) > 0 {
		return false
	}
	c, remove, err := r.ownIndex()
	if err != nil {
		return false
	}
	defer remove()
	// This reads files that are no Go files, whose clean filters can write to
	// the repository, as that of Git LFS does, or fail.
	filters, err := r.ask("config", "--name-only", "--get-regexp", `^filter\..*\.(clean|process|required)$`)
	if err != nil {
		return false
	}
	for key := range strings.SplitSeq(filters, "\n") {
		if key == "" {
			continue
		}
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		c.config = append(c.config, "-c", key+"="+value)
	}
	out, err := r.git(c, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", "--no-relative", "--ignore-submodules=all", ref.Commit, "--")
	return err == nil && len(out) == 0
}

// ownIndex makes a call use a copy of the index: git diff writes the index
// when only the times of a file changed, and GIT_OPTIONAL_LOCKS does not stop
// it.
func (r *Repo) ownIndex() (call, func(), error) {
	dir, remove, err := tempdir.Make("golyze-index-")
	if err != nil {
		return call{}, nil, err
	}
	index := filepath.Join(dir, "index")
	if err := r.copyIndex(index); err != nil {
		remove()
		return call{}, nil, err
	}
	return call{env: []string{"GIT_INDEX_FILE=" + index}}, remove, nil
}

func (r *Repo) copyIndex(to string) error {
	from, err := r.gitPath("index")
	if err != nil {
		return err
	}
	fi, err := os.Stat(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		return err
	}
	// git takes a file modified before the index was written for unchanged
	// when its size is the same. With a later time on the copy, an edit made
	// right after the index was written would be missed.
	return os.Chtimes(to, time.Now(), fi.ModTime())
}

// ignored returns those of the files that git neither tracks nor would add,
// given relative to the working tree's top.
func (r *Repo) ignored(files []string) ([]string, error) {
	known := map[string]bool{}
	for chunk := range slices.Chunk(files, 500) {
		out, err := r.git(call{}, append([]string{"--literal-pathspecs", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "--"}, chunk...)...)
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(string(out), "\x00") {
			known[name] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(files), func(f string) bool { return known[f] }), nil
}

// emptyBlob returns the name of the empty file in a repository whose commits
// have names like commit: git has two hash functions.
func emptyBlob(commit string) string {
	if len(commit) == 64 {
		return "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813"
	}
	return "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391"
}

// Has reports whether git has a file at ref, given relative to the working
// tree's top.
func (r *Repo) Has(ref Reference, name string) bool {
	return r.tryAsk("cat-file", "-t", ref.Commit+":"+name) == "blob"
}
