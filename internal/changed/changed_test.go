package changed

import (
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
	"github.com/golyze/golyze/internal/report"
)

// testRepo is a git repository with one commit.
type testRepo struct {
	*Repo
	t   *testing.T
	ref Reference
	// commits counts them for their messages: two with the same files and parent within a
	// second would be one commit.
	commits int
}

func newRepo(t *testing.T, files map[string]string) *testRepo {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com", "GOWORK": "",
	} {
		t.Setenv(k, v)
	}
	r := &testRepo{Repo: &Repo{Root: t.TempDir()}, t: t}
	r.run("init", "-q", "-b", "main")
	r.write(files)
	r.commit()
	repo, err := Open(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	r.Repo = repo
	r.ref = r.reference("HEAD")
	return r
}

func (r *testRepo) run(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.Root
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (r *testRepo) commit() {
	r.t.Helper()
	r.run("add", "-A")
	r.commits++
	r.run("commit", "-q", "--allow-empty", "-m", fmt.Sprint("commit ", r.commits))
}

func (r *testRepo) write(files map[string]string) {
	r.t.Helper()
	for name, text := range files {
		p := filepath.Join(r.Root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *testRepo) reference(rev string) Reference {
	r.t.Helper()
	ref, err := r.Reference(rev)
	if err != nil {
		r.t.Fatal(err)
	}
	return ref
}

func (r *testRepo) before(cacheDir string, files ...string) *Tree {
	r.t.Helper()
	for i, f := range files {
		files[i] = filepath.Join(r.Root, f)
	}
	tree, err := r.Before(r.ref, Run{Dir: r.Root, CacheDir: cacheDir, Files: files, Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
	if err != nil {
		r.t.Fatal(err)
	}
	return tree
}

// names lists the files of a tree's copy of the repository.
func (r *testRepo) names(t *Tree) string {
	r.t.Helper()
	var out []string
	top := t.Path(r.Root)
	err := filepath.WalkDir(top, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(top, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Join(out, " ")
}

func TestDiff(t *testing.T) {
	r := newRepo(t, map[string]string{
		"edit.go":        "1\n2\n3\n4\n5\n6\n",
		"old.go":         "a\nb\nc\nd\n",
		"moved.go":       "e\nf\ng\nh\n",
		"gone.go":        "x\n",
		"same.go":        "y\n",
		"dir/日本 \"q.go":  "1\n2\n",
		"sub/go.mod":     "module m\n",
		".gitattributes": "gen.go -diff\n",
		"gen.go":         "1\n2\n",
		"notes.txt":      "1\n",
	})
	// Settings that change what git diff prints.
	for k, v := range map[string]string{"diff.noprefix": "true", "diff.interHunkContext": "9", "color.ui": "always", "diff.external": "false", "diff.renames": "false"} {
		r.run("config", k, v)
	}
	r.write(map[string]string{
		"edit.go":       "0\n1\n2\nthree\n4\n6\n++ b/same.go\n", // 0 added, 3 edited, 5 gone
		"new.go":        "n\n",
		"dir/日本 \"q.go": "0\n1\n2\n",
		"sub/go.mod":    "// c\nmodule m\n",
		"gen.go":        "0\n1\n2\n",
		"notes.txt":     "2\n",
	})
	r.run("mv", "old.go", "renamed.go")
	for old, name := range map[string]string{"moved.go": "untracked.go", "gone.go": "../gone.go"} {
		if err := os.Rename(filepath.Join(r.Root, old), filepath.Join(r.Root, name)); err != nil {
			t.Fatal(err)
		}
	}
	status := r.run("status", "--porcelain")
	index, err := os.ReadFile(filepath.Join(r.Root, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Diff(r.ref)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		file string
		old  string
		line []int // the old line of each line
	}{
		{"edit.go", "edit.go", []int{0, 1, 2, 0, 4, 6, 0}},
		{"new.go", "", []int{0}},
		{"renamed.go", "old.go", []int{1, 2, 3, 4}},
		{"untracked.go", "moved.go", []int{1, 2, 3, 4}},
		{"same.go", "same.go", []int{1}},
		{"dir/日本 \"q.go", "dir/日本 \"q.go", []int{0, 1, 2}},
		{"sub/go.mod", "sub/go.mod", []int{0, 1}},
		{"gen.go", "gen.go", []int{0, 1, 2}},
	} {
		var lines []int
		for i := range tc.line {
			lines = append(lines, d.OldLine(tc.file, i+1))
		}
		if old := d.Old(tc.file); old != tc.old || !slices.Equal(lines, tc.line) {
			t.Errorf("%s: was %q with lines %v, want %q with %v", tc.file, old, lines, tc.old, tc.line)
		}
	}
	if after, err := os.ReadFile(filepath.Join(r.Root, ".git", "index")); err != nil || string(after) != string(index) {
		t.Errorf("the index changed (%v)", err)
	}
	if after := r.run("status", "--porcelain"); after != status {
		t.Errorf("status:\n%swant\n%s", after, status)
	}
	if out := r.run("fsck", "--unreachable"); strings.Contains(out, "unreachable") {
		t.Errorf("objects were written: %s", out)
	}
}

// The index records when it was written, and git trusts it about files older
// than that.
func TestDiffSeesAnEditRightAfterTheIndexWasWritten(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "0\n"})
	r.write(map[string]string{"new.go": "n\n"})
	// Otherwise git also compares what the test cannot set.
	r.run("config", "core.trustctime", "false")
	// Long ago, so that an index copied now is clearly newer.
	file, index, then := filepath.Join(r.Root, "a.go"), filepath.Join(r.Root, ".git", "index"), time.Now().Add(-time.Hour)
	set := func(name string) {
		t.Helper()
		if err := os.Chtimes(name, then, then); err != nil {
			t.Fatal(err)
		}
	}
	r.write(map[string]string{"a.go": "1\n"})
	set(file)
	r.run("add", "a.go")
	r.run("commit", "-q", "-m", "2")
	r.ref = r.reference("HEAD")
	r.write(map[string]string{"a.go": "2\n"})
	set(file)
	set(index)
	d, err := r.Diff(r.ref)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.OldLine("a.go", 1); got != 0 {
		t.Errorf("the edited line maps to %d", got)
	}
}

// golyze lints the file as it is, whatever git was told of it.
func TestDiffSeesAnEditThatGitWasToldToIgnore(t *testing.T) {
	for _, flag := range []string{"assume-unchanged", "skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			r := newRepo(t, map[string]string{"a.go": "1\n2\n", "same.go": "1\n", "left out.go": "1\n"})
			r.run("update-index", "--"+flag, "a.go", "same.go", "left out.go")
			r.write(map[string]string{"a.go": "1\n3\n", "new.go": "1\n"})
			if err := os.Remove(filepath.Join(r.Root, "left out.go")); err != nil {
				t.Fatal(err)
			}
			was := r.run("ls-files", "-v")
			d, err := r.Diff(r.ref)
			if err != nil {
				t.Fatal(err)
			}
			if got := d.Changed(); !slices.Equal(got, []string{"a.go", "new.go"}) {
				t.Errorf("changed %q", got)
			}
			if one, two := d.OldLine("a.go", 1), d.OldLine("a.go", 2); one != 1 || two != 0 {
				t.Errorf("the lines were %d and %d, want 1 and 0", one, two)
			}
			// As of a sparse checkout.
			if !d.hidden(r.Repo, "left out.go") {
				t.Error("the file that is not there counts as removed")
			}
			if now := r.run("ls-files", "-v"); now != was {
				t.Errorf("the index has\n%swant\n%s", now, was)
			}
		})
	}
}

// git writes an index whose times are out of date when it reads it.
func TestDiffLeavesTheIndex(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	file, index := filepath.Join(r.Root, "a.go"), filepath.Join(r.Root, ".git", "index")
	then := time.Now().Add(-time.Hour)
	if err := os.Chtimes(file, then, then); err != nil {
		t.Fatal(err)
	}
	was, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Diff(r.ref); err != nil {
		t.Fatal(err)
	}
	if is, err := os.ReadFile(index); err != nil || string(is) != string(was) {
		t.Errorf("the index changed (%v)", err)
	}
}

func TestReferenceWithoutACommit(t *testing.T) {
	r := newRepo(t, nil)
	r.run("update-ref", "-d", "HEAD")
	const none = "this repository has no commit yet, so there is nothing to compare with: "
	fails := func(want string, revs ...string) {
		t.Helper()
		for _, rev := range revs {
			var re *ReferenceError
			if _, err := r.Reference(rev); !errors.As(err, &re) || err.Error() != want {
				t.Errorf("Reference(%q): %v, want %q", rev, err, want)
			}
		}
	}
	forNew := none + "run golyze run without --new, or commit first and pass --new=HEAD"
	fails(forNew, "", "HEAD", strings.Repeat("0", 40))
	r.run("remote", "add", "origin", "nowhere")
	fails(forNew, "")
	r.flag = "--base"
	fails(none+"commit the code first, then pass --base=HEAD", "", "HEAD")
	r.flag = "--new"

	r.write(map[string]string{"a.go": "1\n"})
	r.commit()
	r.run("checkout", "-q", "--orphan", "other")
	fails("--new=HEAD: unknown revision; if it exists elsewhere, "+fetchHistory, "HEAD")
}

func TestReference(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	base := r.ref.Commit
	fails := func(rev, want string) {
		t.Helper()
		var re *ReferenceError
		if _, err := r.Reference(rev); !errors.As(err, &re) || !strings.Contains(err.Error(), want) {
			t.Errorf("Reference(%q): %v, want a ReferenceError with %q", rev, err, want)
		}
	}
	is := func(rev, commit, name string) {
		t.Helper()
		if ref, err := r.Reference(rev); err != nil || ref.Commit != commit || ref.Name != name {
			t.Errorf("Reference(%q) = %v, %v, want %s %s", rev, ref, err, commit, name)
		}
	}
	fails("", "no remote")
	fails("nosuch", "unknown revision")
	fails("--all", "unknown revision")
	fails("^HEAD", "unknown revision")
	fails("HEAD:a.go", "unknown revision")
	zero, gone := strings.Repeat("0", len(base)), strings.Repeat("1", len(base))
	fails(gone, "unknown revision")
	fails(zero, "names no commit, as there is none before the first push of a branch: run golyze run without --new,")

	r.run("remote", "add", "upstream", "nowhere")
	fails("", "fetch-depth: 0")
	r.run("update-ref", "refs/remotes/upstream/trunk", base)
	fails("", "run git remote set-head upstream --auto, or pass --new=upstream/<branch>")
	fails(zero, "pass --new without a revision, to compare with the remote's default branch")
	r.run("update-ref", "refs/remotes/upstream/master", base)
	fails(zero, "run golyze run without --new,") // the merge base is HEAD
	r.run("commit", "-q", "--allow-empty", "-m", "mine")
	is("", base, "upstream/master")
	mine, err := r.Repo.commit("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	for _, rev := range []string{":/mine", "HEAD^{/mine}"} {
		is(rev, mine, rev)
	}
	fails(":/nosuch", "unknown revision")
	fails(zero, "pass --new without a revision, to compare with the merge base with upstream/master")
	fails(gone, "run git fetch upstream "+gone+" first,")
	forBase, err := OpenForBase(r.Root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := forBase.Reference(zero); err == nil || !strings.HasSuffix(err.Error(), ": leave out --base") {
		t.Errorf("--base with zeros: %v", err)
	}
	is("HEAD", strings.TrimSpace(r.run("rev-parse", "HEAD")), "HEAD")

	r.run("remote", "add", "fork", "nowhere")
	fails("", "which of the remotes")
	r.run("config", "branch.main.remote", "upstream")
	is("", base, "upstream/master")

	r.run("remote", "add", "origin", "nowhere")
	r.run("update-ref", "refs/remotes/origin/main", base)
	r.run("update-ref", "refs/remotes/origin/trunk", base)
	is("", base, "origin/main")
	r.run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk")
	is("", base, "origin/trunk")
	// The default branch was renamed since.
	r.run("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/nosuch")
	is("", base, "origin/main")

	r.run("checkout", "-q", "--orphan", "alone")
	r.run("commit", "-q", "--allow-empty", "-m", "alone")
	fails("", "no merge base")
}

// A clone of one branch is set to fetch no other, so that a git fetch does not bring the
// default branch.
func TestReferenceInACloneOfOneBranch(t *testing.T) {
	advice := regexp.MustCompile(`: run (.*), or pass --new=`)
	for _, name := range []string{"main", "develop"} {
		r := newRepo(t, map[string]string{"a.go": "1\n"})
		r.run("branch", "-m", name)
		r.write(map[string]string{"a.go": "2\n"})
		r.commit()
		base := strings.TrimSpace(r.run("rev-parse", "HEAD"))
		r.run("checkout", "-q", "-b", "feature")
		for range 2 {
			r.commit()
		}
		r.run("checkout", "-q", name)
		for _, how := range []string{"--depth=1", "--single-branch"} {
			for _, branch := range []string{"feature", "topic"} {
				t.Run(strings.Join([]string{name, how, branch}, " "), func(t *testing.T) {
					top := t.TempDir()
					r.run("clone", "-q", how, "--branch=feature", "file://"+filepath.ToSlash(r.Root), top)
					clone, err := Open(top)
					if err != nil {
						t.Fatal(err)
					}
					c := &testRepo{Repo: clone, t: t}
					if branch != "feature" {
						c.run("checkout", "-q", "-b", branch)
					}
					if _, err := c.Reference("origin/" + name); err == nil || !strings.Contains(err.Error(), "if it exists elsewhere, run git remote set-branches origin '*' && git fetch ") {
						t.Errorf("with a revision: %v", err)
					}
					ref, err := c.Reference("")
					// The second time, git before 2.48 has not recorded the default branch.
					for range 2 {
						if err == nil {
							break
						}
						run := advice.FindStringSubmatch(err.Error())
						if run == nil {
							t.Fatalf("no command in %q", err)
						}
						cmd := exec.Command("sh", "-c", run[1])
						cmd.Dir = top
						if out, err := cmd.CombinedOutput(); err != nil {
							t.Fatalf("%s: %v\n%s", run[1], err, out)
						}
						ref, err = c.Reference("")
					}
					if err != nil || ref.Commit != base || ref.Name != "origin/"+name {
						t.Errorf("after the commands: %v, %v, want %s origin/%s", ref, err, base, name)
					}
				})
			}
		}
	}
}

// Without the commit where the two parted, what only the revision added passes for the old
// form of what the change added.
func TestReferenceOfARevisionInAShallowClone(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	r.run("checkout", "-q", "-b", "feature")
	r.commit()
	r.commit()
	r.run("checkout", "-q", "main")
	r.commit()
	r.run("checkout", "-q", "-b", "merged")
	r.run("merge", "-q", "--no-ff", "-m", "merge", "feature")
	r.run("checkout", "-q", "--orphan", "other")
	r.commit()
	r.run("checkout", "-q", "main")
	advice := regexp.MustCompile(`^--new=origin/main: this shallow clone does not have the commit where HEAD .*: run (.*) \(in GitHub Actions, set fetch-depth: 0 `)
	for _, test := range []struct {
		name, branch string
		clone        []string
		fetch        []string
		rev          string
		want         string // the command to run, or "" when there is nothing to say
	}{
		{"parted before what the clone has", "feature", []string{"--depth=1", "--no-single-branch"}, nil, "origin/main", "git fetch --unshallow origin"},
		{"a clone of one branch", "feature", []string{"--depth=1"}, []string{"--depth=1", "origin", "main:refs/remotes/origin/main"}, "origin/main", "git remote set-branches origin '*' && git fetch --unshallow origin"},
		{"parted in what the clone has", "feature", []string{"--depth=3", "--no-single-branch"}, nil, "origin/main", ""},
		{"the commit before", "feature", []string{"--depth=2"}, nil, "HEAD~1", ""},
		{"the commit itself", "feature", []string{"--depth=1"}, nil, "HEAD", ""},
		{"a parent that the clone has on its own", "merged", []string{"--depth=1", "--no-single-branch"}, nil, "origin/main", ""},
		{"nothing in common in a whole clone", "other", nil, nil, "origin/main", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			top := t.TempDir()
			r.run(slices.Concat([]string{"clone", "-q", "--branch=" + test.branch}, test.clone, []string{"file://" + filepath.ToSlash(r.Root), top})...)
			clone, err := Open(top)
			if err != nil {
				t.Fatal(err)
			}
			c := &testRepo{Repo: clone, t: t}
			if test.fetch != nil {
				c.run(append([]string{"fetch", "-q"}, test.fetch...)...)
			}
			_, err = c.Reference(test.rev)
			if test.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			if _, ok := errors.AsType[*ReferenceError](err); !ok {
				t.Fatalf("Reference: %v, want a ReferenceError", err)
			}
			run := advice.FindStringSubmatch(err.Error())
			if run == nil || run[1] != test.want {
				t.Fatalf("Reference: %v, want the command %q", err, test.want)
			}
			cmd := exec.Command("sh", "-c", run[1])
			cmd.Dir = top
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", run[1], err, out)
			}
			if _, err := c.Reference(test.rev); err != nil {
				t.Errorf("after the command: %v", err)
			}
		})
	}
}

func TestReferenceDuringAMerge(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	r.run("remote", "add", "origin", "nowhere")
	// Two empty commits made on one parent within a second would be one commit.
	commit := func(file string) {
		t.Helper()
		r.write(map[string]string{file: ""})
		r.commit()
	}
	branch := func(name, from, file string) {
		t.Helper()
		r.run("checkout", "-q", "-b", name, from)
		commit(file)
	}
	init := r.ref.Commit
	commit("main")
	main := strings.TrimSpace(r.run("rev-parse", "HEAD"))
	r.run("update-ref", "refs/remotes/origin/main", main)
	branch("other", init, "other")
	branch("mine", init, "mine")
	branch("later", main, "later")
	is := func(head string, merged ...string) {
		t.Helper()
		r.run("checkout", "-q", "--detach", head)
		r.run(append([]string{"merge", "-q", "--no-commit", "--no-ff"}, merged...)...)
		for _, state := range []string{"during", "after"} {
			if got := r.reference("").Commit; got != main {
				t.Errorf("merging %v into %s, %s the merge: %s, want %s", merged, head, state, got, main)
			}
			r.commit()
		}
	}
	is("main", "other")
	is("other", "main")
	// An octopus merge of which only the last commit has that of origin/main.
	is("mine", "other", "later")
}

func TestOpenOutsideARepository(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	var re *ReferenceError
	if _, err := Open(dir); !errors.As(err, &re) {
		t.Errorf("Open: %v, want a ReferenceError", err)
	}
}

func TestTree(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cache func(t *testing.T) string
	}{
		{"cached", func(t *testing.T) string { return t.TempDir() }},
		{"no cache", func(*testing.T) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, map[string]string{".gitignore": "*.gen.go\n", "a.go": "1\n", "gone.go": "g\n"})
			cacheDir := tc.cache(t)
			r.write(map[string]string{"a.go": "2\n", "new.go": "n\n", "d/x.gen.go": "x1\n"})
			if err := os.Remove(filepath.Join(r.Root, "gone.go")); err != nil {
				t.Fatal(err)
			}
			files := []string{"a.go", "new.go", "d/x.gen.go", "nosuch.gen.go", "../outside.go"}
			check := func(want string, contents map[string]string, files ...string) {
				t.Helper()
				tree := r.before(cacheDir, files...)
				defer tree.Close()
				if got := r.names(tree); got != want {
					t.Errorf("files %q, want %q", got, want)
				}
				for name, text := range contents {
					if b, err := os.ReadFile(filepath.Join(tree.Path(r.Root), name)); err != nil || string(b) != text {
						t.Errorf("%s: %q, %v, want %q", name, b, err, text)
					}
				}
			}
			check(".gitignore a.go d/x.gen.go gone.go", map[string]string{"a.go": "1\n", "d/x.gen.go": "x1\n"}, slices.Clone(files)...)
			r.write(map[string]string{"d/x.gen.go": "x22\n"})
			check(".gitignore a.go d/x.gen.go gone.go", map[string]string{"d/x.gen.go": "x22\n"}, slices.Clone(files)...)

			// At the next commit git has the file that was a copy.
			first := r.ref
			r.run("add", "-Af", ".")
			r.run("commit", "-q", "-m", "2")
			r.ref = r.reference("HEAD")
			r.write(map[string]string{"d/x.gen.go": "x333\n"})
			check(".gitignore a.go d/x.gen.go new.go", map[string]string{"a.go": "2\n", "d/x.gen.go": "x22\n"}, slices.Clone(files)...)
			r.ref = first
			r.run("rm", "-q", "--cached", "d/x.gen.go")
			check(".gitignore a.go d/x.gen.go gone.go", map[string]string{"a.go": "1\n", "d/x.gen.go": "x333\n"}, slices.Clone(files)...)
			check(".gitignore a.go gone.go", nil, "a.go")
		})
	}
}

// A link at the reference where the working tree has a directory must not
// lead a copy out of the tree.
func TestTreeCopiesNothingThroughALink(t *testing.T) {
	outside := t.TempDir()
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	if err := os.Symlink(outside, filepath.Join(r.Root, "gen")); err != nil {
		t.Skip(err)
	}
	r.commit()
	r.ref = r.reference("HEAD")
	if err := os.Remove(filepath.Join(r.Root, "gen")); err != nil {
		t.Fatal(err)
	}
	r.write(map[string]string{".gitignore": "gen/\n", "gen/x.go": "x\n"})
	r.before(t.TempDir(), "gen/x.go").Close()
	if left, err := os.ReadDir(outside); err != nil || len(left) > 0 {
		t.Errorf("written outside the tree: %v, %v", left, err)
	}
}

func TestTreeAfterAnInterruptedRun(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	cacheDir := t.TempDir()
	tree := r.before(cacheDir)
	home := filepath.Dir(tree.root)
	tree.Close()
	stop := errors.New("stopped")
	if err := tree.change(filepath.Join(home, "state.json"), func() error { return stop }); err != stop {
		t.Fatal(err)
	}
	for _, name := range []string{"index.lock", "root/half"} {
		if err := os.WriteFile(filepath.Join(home, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree.Path(r.Root), "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	tree = r.before(cacheDir)
	defer tree.Close()
	if b, err := os.ReadFile(filepath.Join(tree.Path(r.Root), "a.go")); err != nil || string(b) != "1\n" {
		t.Errorf("a.go: %q, %v", b, err)
	}
}

func TestTreeIsLockedUntilClose(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	cacheDir := t.TempDir()
	if _, err := lock(filepath.Join(cacheDir, "probe")); errors.Is(err, errNoLock) {
		t.Skip(err)
	}
	first := r.before(cacheDir)
	second := make(chan *Tree)
	go func() {
		tree, err := r.Before(r.ref, Run{Dir: r.Root, CacheDir: cacheDir, Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
		if err != nil {
			t.Error(err)
		}
		second <- tree
	}()
	select {
	case <-second:
		t.Fatal("a second run got the tree while the first had it")
	case <-time.After(100 * time.Millisecond):
	}
	first.Close()
	(<-second).Close()
}

func TestMatch(t *testing.T) {
	const old = "func f() { // 18\n\ta()\n\tb()\n}\n\nfunc moved() { c() }\n"
	r := newRepo(t, map[string]string{"x.go": old, "y.go": "d()\n", "same.go": "e(g())\n"})
	tree := r.before(t.TempDir())
	defer tree.Close()
	r.write(map[string]string{
		"x.go": "// new\nfunc f() { // 25\n\ta()\n\tb(2)\n\ta() // more\n}\n",
		"z.go": "func moved() { c() }\n",
	})
	r.run("mv", "y.go", "renamed.go")
	diff, err := r.Diff(r.ref)
	if err != nil {
		t.Fatal(err)
	}
	type at struct {
		rule, text, file string
		line             int
	}
	issues := func(top string, list []at) []report.Issue {
		var out []report.Issue
		for _, a := range list {
			out = append(out, report.Issue{Rule: a.rule, Text: a.text, Pos: token.Position{Filename: filepath.Join(top, a.file), Line: a.line}})
		}
		return out
	}
	before := issues(tree.Path(r.Root), []at{
		{"cyclo", "complexity 18 of f", "x.go", 1},
		{"unchecked", "a", "x.go", 2},
		{"unchecked", "b", "x.go", 3},
		{"unchecked", "c", "x.go", 6},
		{"unchecked", "d", "y.go", 1},
		{"unchecked", "e", "same.go", 1},
	})
	now := []at{
		{"cyclo", "complexity 25 of f", "x.go", 2},
		{"unchecked", "a", "x.go", 3},
		{"unchecked", "b", "x.go", 4}, // the line was edited
		{"unchecked", "a", "x.go", 5}, // one more
		{"other", "a", "x.go", 3},     // another rule
		{"unchecked", "c", "z.go", 1}, // moved
		{"unchecked", "d", "renamed.go", 1},
		{"unchecked", "g", "same.go", 1}, // caused by a change elsewhere
		{"unchecked", "e", "same.go", 1},
	}
	same := func(_ string, data []byte) []byte { return data }
	edits, err := r.Edits(r.ref, diff, same)
	if err != nil {
		t.Fatal(err)
	}
	added, existing, err := Match(diff, edits, tree, issues(r.Root, now), before, func(string) bool { return false }, same)
	if err != nil {
		t.Fatal(err)
	}
	want := issues(r.Root, []at{now[3], now[4], now[7]})
	if !slices.Equal(added, want) {
		t.Errorf("added %v\nwant %v", added, want)
	}
	if len(existing) != len(now)-len(want) {
		t.Errorf("%d existing, want %d", len(existing), len(now)-len(want))
	}
}

func TestWithoutNumbers(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"cyclomatic complexity 18 of func `f` is high (> 10)", "cyclomatic complexity 25 of func `f` is high (> 10)", true},
		{"3-20 lines are duplicate of `a.go:30-47`", "4-21 lines are duplicate of `a.go:31-48`", true},
		{"use of weak hash sha1", "use of weak hash sha256", false},
		{"v1 is deprecated", "v2 is deprecated", false},
	} {
		if same := withoutNumbers(tc.a) == withoutNumbers(tc.b); same != tc.same {
			t.Errorf("%q and %q: same %v, want %v", tc.a, tc.b, same, tc.same)
		}
	}
}

func TestIgnored(t *testing.T) {
	r := newRepo(t, map[string]string{".gitignore": "*.gen.go\n", "a.go": "1\n"})
	r.write(map[string]string{"new.go": "n\n", "x.gen.go": "x\n", "staged.go": "s\n"})
	r.run("add", "staged.go")
	got, err := r.ignored([]string{"a.go", "new.go", "nosuch.go", "staged.go", "x.gen.go"})
	if want := []string{"nosuch.go", "x.gen.go"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("ignored: %q, %v, want %q", got, err, want)
	}
}

func TestGitRunsNoHooks(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	ran := filepath.Join(t.TempDir(), "ran")
	r.write(map[string]string{".git/hooks/post-index-change": "#!/bin/sh\ntouch '" + ran + "'\n", "new.go": "n\n"})
	if err := os.Chmod(filepath.Join(r.Root, ".git/hooks/post-index-change"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.run("config", "hook.x.event", "post-index-change")
	r.run("config", "hook.x.command", "touch '"+ran+"'")
	if _, err := r.Diff(r.ref); err != nil {
		t.Fatal(err)
	}
	r.before(t.TempDir()).Close()
	if _, err := os.Stat(ran); err == nil {
		t.Error("the hook ran")
	}
}

// The go command adds checksums to the workspace's file.
func TestTreeHasItsOwnWorkspaceFiles(t *testing.T) {
	r := newRepo(t, map[string]string{"r/go.mod": "module r\n"})
	top := filepath.Join(r.Root, "r")
	r.run("init", "-q", "r") // a repository below the workspace
	r.write(map[string]string{"go.work": "go 1.25\n\nuse ./r\n", "go.work.sum": "a\n"})
	repo, err := Open(top)
	if err != nil {
		t.Fatal(err)
	}
	inner := &testRepo{Repo: repo, t: t}
	inner.commit()
	inner.ref = inner.reference("HEAD")
	cacheDir := t.TempDir()
	for _, sum := range []string{"a\n", "b\n"} {
		r.write(map[string]string{"go.work.sum": sum})
		tree := inner.before(cacheDir)
		file := tree.Path(filepath.Join(r.Root, "go.work.sum"))
		if b, err := os.ReadFile(file); err != nil || string(b) != sum {
			t.Errorf("the copy has %q, %v, want %q", b, err, sum)
		}
		if err := os.WriteFile(file, []byte("more\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		tree.Close()
		if b, err := os.ReadFile(filepath.Join(r.Root, "go.work.sum")); err != nil || string(b) != sum {
			t.Errorf("the user's file has %q, %v, want %q", b, err, sum)
		}
	}
}

func TestTreeStaysLockedForItsCommands(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	cacheDir := t.TempDir()
	if _, err := lock(filepath.Join(cacheDir, "probe")); errors.Is(err, errNoLock) {
		t.Skip(err)
	}
	first := r.before(cacheDir)
	cmd := first.Command("cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = first.lock.Close() // as when the process is killed
	second := make(chan *Tree)
	go func() {
		tree, err := r.Before(r.ref, Run{Dir: r.Root, CacheDir: cacheDir, Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
		if err != nil {
			t.Error(err)
		}
		second <- tree
	}()
	select {
	case <-second:
		t.Fatal("the tree was given away while a command used it")
	case <-time.After(100 * time.Millisecond):
	}
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	(<-second).Close()
}

// What a Go rule starts can outlive the command on the tree, with its lock.
func TestCloseFreesTheTree(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	cacheDir := t.TempDir()
	if _, err := lock(filepath.Join(cacheDir, "probe")); errors.Is(err, errNoLock) {
		t.Skip(err)
	}
	first := r.before(cacheDir)
	left := first.Command("sleep", "600")
	if err := left.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = left.Process.Kill(), left.Wait() }()
	first.Close()
	second := make(chan *Tree, 1)
	go func() {
		tree, err := r.Before(r.ref, Run{Dir: r.Root, CacheDir: cacheDir, Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
		if err != nil {
			t.Error(err)
			return
		}
		second <- tree
	}()
	select {
	case tree := <-second:
		tree.Close()
	case <-time.After(30 * time.Second):
		t.Fatal("the process that is left keeps the tree")
	}
}

func TestTreeKeepsFilesPrivate(t *testing.T) {
	r := newRepo(t, map[string]string{".gitignore": "secret\n"})
	r.write(map[string]string{"secret": "s\n"})
	if err := os.Chmod(filepath.Join(r.Root, "secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	tree := r.before(t.TempDir(), "secret")
	defer tree.Close()
	for name, want := range map[string]os.FileMode{filepath.Dir(tree.root): 0o700, filepath.Join(tree.Path(r.Root), "secret"): 0o600} {
		if fi, err := os.Stat(name); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v, want %v", name, fi.Mode(), err, want)
		}
	}
}

func TestTreePattern(t *testing.T) {
	r := newRepo(t, map[string]string{"a/a.go": "1\n", "b/c/c.go": "1\n"})
	for _, tc := range []struct{ dir, pattern, want string }{
		{".", "./...", "./..."},
		{".", ".", "."},
		{".", "./a", "./a"},
		{".", "./a...", "./a..."},
		{".", "a.example/x/...", "a.example/x/..."},
		{".", "./new/...", ""},
		{"b/c", "../../...", "../../..."},
		{"b/c", "../../a", "../../a"},
		{"b/new", "../../...", "../..."},
		{"b/new", "./...", ""},
		{"b/new", "../c", "./c"},
	} {
		dir := filepath.Join(r.Root, tc.dir)
		tree, err := r.Before(r.ref, Run{Dir: dir, Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
		if err != nil {
			t.Fatal(err)
		}
		got, ok := tree.Pattern(dir, tc.pattern)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s in %s: %q, %v, want %q", tc.pattern, tc.dir, got, ok, tc.want)
		}
		if abs, ok := tree.Pattern(dir, filepath.Join(r.Root, "a")+"/..."); !ok || !strings.HasSuffix(abs, "a/...") || filepath.IsAbs(abs) {
			t.Errorf("an absolute pattern in %s: %q, %v", tc.dir, abs, ok)
		}
		tree.Close()
	}
}

func TestSettingsDoNotChangeTheDiff(t *testing.T) {
	r := newRepo(t, map[string]string{"d/a.go": "a\nb\nc\nd\n", "d/b.go": "e\nf\ng\nh\n"})
	r.run("config", "diff.renameLimit", "1")
	r.run("mv", "d/a.go", "d/a2.go")
	r.run("mv", "d/b.go", "d/b2.go")
	r.write(map[string]string{"d/a2.go": "a\nb\nc\nD\n", "d/b2.go": "e\nf\ng\nH\n"})
	for _, env := range []string{"", "GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS"} {
		t.Run(env, func(t *testing.T) {
			if env != "" {
				t.Setenv(env, "1")
			}
			d, err := r.Diff(r.ref)
			if err != nil {
				t.Fatal(err)
			}
			if a, b := d.Old("d/a2.go"), d.Old("d/b2.go"); a != "d/a.go" || b != "d/b.go" || d.OldLine("d/a2.go", 4) != 0 {
				t.Errorf("renamed from %q and %q, line 4 was %d", a, b, d.OldLine("d/a2.go", 4))
			}
			if _, err := r.ignored([]string{"d/a2.go"}); err != nil {
				t.Error(err)
			}
		})
	}
}

// Which lines a change edited is the same for everyone who runs golyze on it.
func TestSettingsDoNotChangeTheEditedLines(t *testing.T) {
	const (
		calls = "func A() {\n\tp()\n\tp()\n\tp()\n\tp()\n}\n"
		loop  = "\tfor {\n\t\tp()\n\t}\n"
	)
	r := newRepo(t, map[string]string{"swap.go": "func F() {\n\tx := 1\n\tq(x)\n}\n" + calls, "loop.go": loop})
	r.write(map[string]string{"swap.go": calls + "func F() {\n\tx := 2\n\tq(x)\n}\n", "loop.go": "\tfor {\n\t\tq()\n\t}\n\n" + loop})
	files := func() map[string]*fileDiff {
		t.Helper()
		d, err := r.Diff(r.ref)
		if err != nil {
			t.Fatal(err)
		}
		return d.files
	}
	want := files()
	for _, set := range [][2]string{{"diff.algorithm", "patience"}, {"diff.indentHeuristic", "false"}, {"diff.context", "3"}, {"GIT_DIFF_OPTS", "-u3"}} {
		t.Run(set[0], func(t *testing.T) {
			if strings.HasPrefix(set[0], "GIT_") {
				t.Setenv(set[0], set[1])
			} else {
				r.run("config", set[0], set[1])
				defer r.run("config", "--unset", set[0])
			}
			if got := files(); !reflect.DeepEqual(got, want) {
				t.Errorf("swap.go %v, loop.go %v, want %v and %v", got["swap.go"], got["loop.go"], want["swap.go"], want["loop.go"])
			}
		})
	}
}

func TestTreeIsMadeAgainWhenFilesAreMissing(t *testing.T) {
	r := newRepo(t, map[string]string{".gitignore": "x.go\n", "a.go": "1\n", "d/b.go": "1\n"})
	r.write(map[string]string{"x.go": "x\n"})
	cacheDir := t.TempDir()
	for _, gone := range []string{"", "a.go", "d", "x.go", ".", "index", ""} {
		tree := r.before(cacheDir, "x.go")
		if got, want := r.names(tree), ".gitignore a.go d/b.go x.go"; got != want {
			t.Errorf("files %q, want %q", got, want)
		}
		at := filepath.Join(tree.Path(r.Root), gone)
		if gone == "index" {
			at = filepath.Join(filepath.Dir(tree.root), gone)
			if err := os.Remove(filepath.Join(tree.Path(r.Root), "a.go")); err != nil {
				t.Fatal(err)
			}
		}
		if gone == "" {
			at = filepath.Join(tree.root, "nosuch")
		}
		if err := os.RemoveAll(at); err != nil {
			t.Fatal(err)
		}
		tree.Close()
	}
}

func TestTreeIsWholeInASparseCheckout(t *testing.T) {
	r := newRepo(t, map[string]string{"a/a.go": "1\n", "b/b.go": "1\n"})
	r.run("sparse-checkout", "set", "--cone", "a")
	tree := r.before(t.TempDir())
	defer tree.Close()
	if got, want := r.names(tree), "a/a.go b/b.go"; got != want {
		t.Errorf("files %q, want %q", got, want)
	}
}

// macOS and Windows find a directory whatever the case of its name.
func TestDirectoryInAnotherLetterCase(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(parent, "Repo")
	if err := os.MkdirAll(top, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(parent, "repo")
	lettercasetest.Need(t, other)
	r := newRepo(t, map[string]string{"go.mod": "module m\n"})
	if out, err := exec.Command("git", "clone", "-q", r.Root, top).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	repo, err := Open(other)
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.work": "go 1.25\n\nuse ./repo\n", "Repo/untracked": ""} {
		if err := os.WriteFile(filepath.Join(parent, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ref, err := repo.Reference("HEAD")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.Before(ref, Run{Dir: other, CacheDir: t.TempDir(), Diff: func() (*Diff, error) { return repo.Diff(ref) }})
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	if left, err := os.ReadDir(tree.Path(repo.Root)); err != nil || len(left) != 1 {
		t.Errorf("the copy holds %v, %v, want go.mod alone", left, err)
	}
	if got, want := tree.Path(other), tree.Path(repo.Root); got != want {
		t.Errorf("the directory is %s in the tree, want %s", got, want)
	}
	if name, ok := repo.Rel(filepath.Join(other, "a.go")); !ok || name != "a.go" {
		t.Errorf("Rel: %q, %v", name, ok)
	}
}

// A go.work above the cache is not the repository's.
func TestCommandsLookForNoWorkspaceAboveTheTree(t *testing.T) {
	r := newRepo(t, map[string]string{"go.mod": "module m\n"})
	tree := r.before(t.TempDir())
	defer tree.Close()
	env := tree.Command("go").Env
	if !slices.Contains(env, "GOFLAGS=-buildvcs=false") {
		t.Errorf("go can run hg in %q", env)
	}
	if !slices.Contains(env, "GOWORK=off") {
		t.Errorf("GOWORK is not off in %q", env)
	}
}

// Whatever git has at the reference, the go command must not reach a file of
// the user through the tree.
func TestTreeLeadsTheGoCommandToNoFileOfTheUser(t *testing.T) {
	shared := t.TempDir()
	r := newRepo(t, map[string]string{"go.mod": "module m\n", "go.work": "go 1.25\n\nuse .\n"})
	for name, text := range map[string]string{"go.work": "go 1.25\n", "go.work.sum": "shared\n", "go.sum": "shared\n"} {
		if err := os.WriteFile(filepath.Join(shared, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"go.work.sum": "go.work.sum", "go.sum": "go.sum", "ws": ""} {
		if err := os.Symlink(filepath.Join(shared, to), filepath.Join(r.Root, link)); err != nil {
			t.Skip(err)
		}
	}
	r.commit()
	r.ref = r.reference("HEAD")
	for _, link := range []string{"go.work.sum", "go.sum", "ws"} {
		if err := os.Remove(filepath.Join(r.Root, link)); err != nil {
			t.Fatal(err)
		}
	}
	r.write(map[string]string{"go.work.sum": "mine\n", "go.sum": "mine\n", "ws/go.work": "go 1.25\n", "local.mod": "module m\n"})

	tree := r.before(t.TempDir())
	for _, name := range []string{"go.work.sum", "go.sum"} {
		at := filepath.Join(tree.Path(r.Root), name)
		if fi, err := os.Lstat(at); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s is no file of the tree: %v, %v", name, fi, err)
		}
		if b, err := os.ReadFile(at); err != nil || string(b) != "shared\n" {
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
	tree.Close()

	t.Setenv("GOWORK", filepath.Join(r.Root, "ws", "go.work"))
	t.Setenv("GOFLAGS", "-mod=vendor -modfile="+filepath.Join(r.Root, "local.mod"))
	tree = r.before(t.TempDir())
	defer tree.Close()
	env := tree.Command("go").Env
	for _, want := range []string{"GOWORK=off", "GOFLAGS=-modfile=" + filepath.Join(tree.Path(r.Root), "local.mod") + " -buildvcs=false"} {
		if !slices.Contains(env, want) {
			t.Errorf("the environment lacks %s", want)
		}
	}
}

func TestTreeIsMadeAgainWhenItsRootIsALink(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "1\n"})
	cacheDir := t.TempDir()
	tree := r.before(cacheDir)
	tree.Close()
	moved := filepath.Join(t.TempDir(), "root")
	if err := os.Rename(tree.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, tree.root); err != nil {
		t.Skip(err)
	}
	r.before(cacheDir).Close()
	if fi, err := os.Lstat(tree.root); err != nil || !fi.IsDir() {
		t.Errorf("the root is still a link: %v, %v", fi, err)
	}
}

func TestMovedBack(t *testing.T) {
	r := newRepo(t, map[string]string{
		"app/a.go": "package app\n// 1\n// 2\n", "app/sub/s.go": "package sub\n// 3\n// 4\n",
		"stay/a.go": "package stay\n// 5\n// 6\n", "stay/b.go": "package stay\n// 7\n// 8\n",
		"had/sub/README": "", "api/a.go": "package api\n// 9\n// 0\n", "gen/README": "",
	})
	r.run("mv", "app", "svc")
	r.run("mv", "stay/b.go", "had/b.go")
	r.run("mv", "api/a.go", "had/sub/a.go")
	d, err := r.Diff(r.ref)
	if err != nil {
		t.Fatal(err)
	}
	moves, err := r.movesTo(r.ref, d)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"svc/x.go":       "app/x.go",
		"svc/data/x.txt": "app/data/x.txt",
		"svc/sub/x.go":   "app/sub/x.go",
		"had/x.go":       "had/x.go", // Go files are left in stay
		"had/sub/x.go":   "api/x.go",
		"had/sub/d/x":    "had/sub/d/x",
		"gen/x.go":       "gen/x.go",
		"x.go":           "x.go",
	} {
		if got := moves.before(name); got != want {
			t.Errorf("%s goes to %s, want %s", name, got, want)
		}
	}
}

// workFile returns the workspace file that a command on the tree uses, and
// fails when the go command would write to a user's file through it.
func (r *testRepo) workFile(t *Tree) string {
	r.t.Helper()
	work := "off"
	for _, v := range t.Command("go").Env {
		if w, ok := strings.CutPrefix(v, "GOWORK="); ok {
			work = w
		}
	}
	for _, name := range []string{work, work + ".sum"} {
		if fi, err := os.Lstat(name); err == nil && !fi.Mode().IsRegular() {
			r.t.Errorf("%s is no file of the tree: %v", name, fi)
		}
	}
	return work
}

// The workspace of the working tree has no module that the reference has, so
// the go command finds the one above it.
func TestTreeOwnsTheWorkspaceItFallsBackTo(t *testing.T) {
	shared := filepath.Join(t.TempDir(), "go.sum")
	if err := os.WriteFile(shared, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := newRepo(t, map[string]string{"go.mod": "module m\n", "go.work": "go 1.25\n\nuse .\n", "sub/m/a.go": "package m\n"})
	if err := os.Symlink(shared, filepath.Join(r.Root, "go.work.sum")); err != nil {
		t.Skip(err)
	}
	r.commit()
	r.ref = r.reference("HEAD")
	if err := os.Remove(filepath.Join(r.Root, "go.mod")); err != nil {
		t.Fatal(err)
	}
	r.write(map[string]string{"sub/go.work": "go 1.25\n\nuse ./m\n", "sub/m/go.mod": "module other\n\ngo 1.25\n\n// nothing like the first\n"})
	tree, err := r.Before(r.ref, Run{Dir: filepath.Join(r.Root, "sub"), Workspace: true, CacheDir: t.TempDir(), Diff: func() (*Diff, error) { return r.Diff(r.ref) }})
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	if got, want := r.workFile(tree), filepath.Join(tree.Path(r.Root), "go.work"); got != want {
		t.Errorf("GOWORK is %s, want %s", got, want)
	}
}

// A replace directive can name any file, also the workspace above.
func TestTreeLinksNoWorkspaceFile(t *testing.T) {
	outer := newRepo(t, nil)
	outer.write(map[string]string{
		"go.work": "go 1.25\n\nuse ./r\n", "go.work.sum": "a\n", "go.mod": "module up\n",
		"r/go.mod": "module r\n\nreplace (\n\ta => ../go.work\n\tb => ../go.work.sum\n\tc => ..\n)\n",
	})
	outer.run("init", "-q", "r")
	repo, err := Open(filepath.Join(outer.Root, "r"))
	if err != nil {
		t.Fatal(err)
	}
	r := &testRepo{Repo: repo, t: t}
	r.commit()
	r.ref = r.reference("HEAD")
	r.write(map[string]string{"go.work": "go 1.25\n\nuse .\n"})
	tree := r.before(t.TempDir())
	defer tree.Close()
	if got := r.workFile(tree); got != "off" {
		t.Errorf("GOWORK is %s, want none", got)
	}
}

// git takes any directory with the right files in it for a git directory, and
// the settings in there can name commands.
func TestOpenTakesNoGitDirectoryOfTheRepository(t *testing.T) {
	r := newRepo(t, map[string]string{"go.mod": "module m\n", "sub/HEAD": "ref: refs/heads/main\n", "sub/objects/x": "", "sub/refs/x": "",
		"sub/config": "[core]\n\trepositoryformatversion = 0\n\tbare = false\n\tworktree = ..\n"})
	if repo, err := Open(filepath.Join(r.Root, "sub")); err == nil {
		t.Errorf("the git directory is %s", repo.gitDir)
	}
	r.run("worktree", "add", "-q", "--detach", filepath.Join(r.Root, "wt"))
	for _, dir := range []string{r.Root, filepath.Join(r.Root, "wt")} {
		if _, err := Open(dir); err != nil {
			t.Error(err)
		}
	}
}

func TestMovedBackWithWhatIsAround(t *testing.T) {
	file := func(pkg, id string) string { return "package " + pkg + "\n// " + id + " 1\n// " + id + " 2\n" }
	for _, tc := range []struct {
		name  string
		files map[string]string
		moves [][2]string
		want  map[string]string
		// packages are where those of before are now, by directory.
		packages map[string]string
	}{
		{"a parent", map[string]string{"internal/svc/s.go": file("svc", "s"), "internal/api/api.proto": "x\n"},
			[][2]string{{"internal", "pkg"}}, map[string]string{"pkg/api/a.pb.go": "internal/api/a.pb.go"}, map[string]string{"internal/svc": "pkg/svc"}},
		{"a module to the top", map[string]string{"back/go.mod": "module m\n// 1\n// 2\n", "back/svc/s.go": file("svc", "s"), "back/api/api.proto": "x\n", "gen/README": "x\n"},
			[][2]string{{"back/go.mod", "go.mod"}, {"back/svc", "svc"}, {"back/api", "api"}},
			map[string]string{"api/a.pb.go": "back/api/a.pb.go", "gen/g.go": "gen/g.go", "go.work": "back/go.work"}, map[string]string{"back/svc": "svc"}},
		{"one after the other", map[string]string{"v1/a.go": file("v1", "a"), "v2/b.go": file("v2", "b")},
			[][2]string{{"v2", "v3"}, {"v1", "v2"}}, map[string]string{"v2/x.go": "v1/x.go", "v3/x.go": "v2/x.go"}, map[string]string{"v1": "v2", "v2": "v3"}},
		{"a file into a package", map[string]string{"app/a.go": file("app", "a"), "lib/b.go": file("lib", "b")},
			[][2]string{{"lib/b.go", "app/b.go"}}, map[string]string{"app/x.go": "app/x.go"}, map[string]string{"lib": "app"}},
		{"two into one", map[string]string{"a/a.go": file("a", "a"), "b/b.go": file("b", "b")},
			[][2]string{{"a/a.go", "c/a.go"}, {"b/b.go", "c/b.go"}}, map[string]string{"c/x.go": "a/x.go"}, map[string]string{"a": "c", "b": "c"}},
		{"a subpackage into a directory without Go files of git", map[string]string{"api/api.proto": "x\n", "internal/util/u.go": file("util", "u")},
			[][2]string{{"internal/util", "api/util"}}, map[string]string{"api/a.pb.go": "api/a.pb.go", "api/util/x.go": "internal/util/x.go"}, map[string]string{"internal/util": "api/util"}},
		{"into a package that lost a file and renamed one", map[string]string{"app/a.go": file("app", "a"), "app/b.go": file("app", "b"), "lib/l.go": file("lib", "l")},
			[][2]string{{"app/a.go", "core/a.go"}, {"app/b.go", "app/app.go"}, {"lib/l.go", "app/l.go"}}, map[string]string{"app/x.go": "app/x.go"}, map[string]string{"lib": "app"}},
		{"a workspace", map[string]string{"ws/a/go.mod": "module a\n// 1\n// 2\n", "ws/a/a.go": file("a", "a")},
			[][2]string{{"ws", "srv"}}, map[string]string{"srv/go.work": "ws/go.work"}, map[string]string{"ws/a": "srv/a"}},
		{"into the place of a removed package", map[string]string{"lib/l.go": file("lib", "l"), "other/o.go": file("other", "o")},
			[][2]string{{"lib/l.go", ""}, {"other/o.go", "lib/o.go"}}, map[string]string{"lib/x.go": "lib/x.go"}, map[string]string{"other": "lib"}},
		{"most files to one of two", map[string]string{"a/1.go": file("a", "1"), "a/2.go": file("a", "2"), "a/3.go": file("a", "3")},
			[][2]string{{"a/1.go", "b/1.go"}, {"a/2.go", "c/2.go"}, {"a/3.go", "c/3.go"}}, map[string]string{"c/x.go": "a/x.go"}, map[string]string{"a": "c"}},
		{"a file out of a package that stays", map[string]string{"a/1.go": file("a", "1"), "a/2.go": file("a", "2")},
			[][2]string{{"a/1.go", "b/1.go"}}, map[string]string{"b/x.go": "b/x.go"}, map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, tc.files)
			for _, m := range tc.moves {
				if m[1] == "" {
					r.run("rm", "-q", m[0])
					continue
				}
				if err := os.MkdirAll(filepath.Join(r.Root, filepath.Dir(m[1])), 0o755); err != nil {
					t.Fatal(err)
				}
				r.run("mv", m[0], m[1])
			}
			d, err := r.Diff(r.ref)
			if err != nil {
				t.Fatal(err)
			}
			moves, err := r.movesTo(r.ref, d)
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range tc.want {
				if got := moves.before(name); got != want {
					t.Errorf("%s goes to %s, want %s", name, got, want)
				}
			}
			places, err := r.PlacesNow(r.ref, d, nil)
			if err != nil {
				t.Fatal(err)
			}
			packages := map[string]string{}
			for from, to := range places.Packages {
				was, _ := r.Rel(from)
				packages[was], _ = r.Rel(to)
			}
			if !maps.Equal(packages, tc.packages) {
				t.Errorf("packages went to %v, want %v", packages, tc.packages)
			}
		})
	}
}

func TestQuotedFlags(t *testing.T) {
	for in, want := range map[string][]string{
		"":                           nil,
		" -a  -b=c\t":                {"-a", "-b=c"},
		`'-modfile=/a b/x.mod' -b`:   {"-modfile=/a b/x.mod", "-b"},
		`"-toolexec='/a b/t' -v" ''`: {"-toolexec='/a b/t' -v", ""},
		`-b=it's"so"`:                {`-b=it's"so"`},
	} {
		got, err := splitQuoted(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %q, %v, want %q", in, got, err, want)
		}
		joined, err := joinQuoted(got)
		if again, _ := splitQuoted(joined); err != nil || !slices.Equal(again, want) {
			t.Errorf("%s becomes %s, %v", in, joined, err)
		}
	}
	if got, err := splitQuoted("-a 'b"); err == nil {
		t.Errorf("no error for an open quote: %q", got)
	}
	if got, err := joinQuoted([]string{`a 'b' "c"`}); err == nil {
		t.Errorf("no error for both quotes: %s", got)
	}
}

// go env GOFLAGS can have quotes, and the last -modfile counts.
func TestTreeReadsQuotedFlags(t *testing.T) {
	r := newRepo(t, map[string]string{"go.mod": "module m\n", "a b/x.mod": "module m\n", "a b/y.mod": "module m\n"})
	in := func(top, name string) string { return filepath.Join(top, "a b", name) }
	t.Setenv("GOFLAGS", "-mod=mod '-modfile="+in(r.Root, "x.mod")+"' \"--modfile="+in(r.Root, "y.mod")+"\" '-toolexec=./tools/wrap -v'")
	tree := r.before(t.TempDir())
	defer tree.Close()
	flags, err := splitQuoted(strings.TrimPrefix(envOf(tree.Command("go"), "GOFLAGS"), "GOFLAGS="))
	if err != nil {
		t.Fatal(err)
	}
	top := tree.Path(r.Root)
	if want := []string{"-mod=mod", "-modfile=" + in(top, "x.mod"), "-modfile=" + in(top, "y.mod"), "-toolexec=" + filepath.Join(r.Root, "tools", "wrap") + " -v", "-buildvcs=false"}; !slices.Equal(flags, want) {
		t.Errorf("GOFLAGS has %q, want %q", flags, want)
	}
	if !slices.Contains(tree.written(), in(top, "y.mod")) {
		t.Errorf("%q lacks the -modfile that go writes to", tree.written())
	}
}

// envOf returns the setting of a variable for a command, which is the last one.
func envOf(cmd *exec.Cmd, name string) string {
	for _, v := range slices.Backward(cmd.Env) {
		if strings.HasPrefix(v, name+"=") {
			return v
		}
	}
	return ""
}

// The files are read at once, also one with a line break in its name, and
// one that is stored as no Go is read through the filters.
func TestContents(t *testing.T) {
	r := newRepo(t, nil)
	r.run("config", "filter.upper.clean", "sed s/package/PACKAGE/")
	r.run("config", "filter.upper.smudge", "sed s/PACKAGE/package/")
	files := map[string]string{"a.go": "package a\n// a", "b\nc.go": "package b\n", "s.go": "package s\n", ".gitattributes": "s.go filter=upper\n"}
	r.write(files)
	r.commit()
	names := []string{"s.go", "b\nc.go", "a.go"}
	got, err := r.contents(r.reference("HEAD"), names)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		if string(got[i]) != files[name] {
			t.Errorf("%q: %q", name, got[i])
		}
	}
}

// The clean filter of a file that is no Go file, such as that of Git LFS, can
// write to the repository, so Unchanged does not start it.
func TestUnchangedStartsNoCleanFilter(t *testing.T) {
	r := newRepo(t, map[string]string{".gitattributes": "*.txt filter=broken\n", "notes.txt": "x\n"})
	ran := filepath.Join(t.TempDir(), "ran")
	for key, value := range map[string]string{"clean": "touch '" + ran + "'; false", "smudge": "cat", "required": "true"} {
		r.run("config", "filter.broken."+key, value)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(r.Root, "notes.txt"), later, later); err != nil {
		t.Fatal(err)
	}
	if !r.Unchanged(r.ref) {
		t.Error("a touched file differs")
	}
	r.write(map[string]string{"notes.txt": "y\n"})
	if r.Unchanged(r.ref) {
		t.Error("an edited file does not differ")
	}
	if _, err := os.Stat(ran); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the clean filter ran (%v)", err)
	}
}
