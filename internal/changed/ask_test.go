package changed

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// failingGit makes the git commands fail whose arguments contain a text, as when git
// cannot read a file or cannot start.
func failingGit(t *testing.T, text string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\"" + text + "\"*) echo 'fatal: cannot read' >&2; exit 128;; esac\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// A git that fails does not say that there is no remote, no default branch or no merge:
// with those answers, the change would be compared with another commit.
func TestReferenceWhereGitFails(t *testing.T) {
	r := newRepo(t, map[string]string{"a.go": "package a\n"})
	r.run("remote", "add", "origin", "none")
	r.run("update-ref", "refs/remotes/origin/main", "HEAD")
	if ref, err := r.Reference(""); err != nil || ref.Name != "origin/main" {
		t.Fatalf("Reference: %v, %v", ref, err)
	}
	for _, command := range []string{" remote ", " symbolic-ref ", " rev-parse --verify ", " rev-parse --git-path ", " merge-base "} {
		t.Run(strings.TrimSpace(command), func(t *testing.T) {
			failingGit(t, command)
			ref, err := r.Reference("")
			if _, ok := errors.AsType[*ReferenceError](err); err == nil || ok || !strings.HasSuffix(err.Error(), "fatal: cannot read") {
				t.Errorf("Reference: %v, %v, want the failure of git", ref, err)
			}
		})
	}
	t.Run("CherryPicking", func(t *testing.T) {
		failingGit(t, " CHERRY_PICK_HEAD ")
		if picking, err := r.CherryPicking(); err == nil {
			t.Errorf("CherryPicking: %v, want the failure of git", picking)
		}
	})
}

func TestCherryPicking(t *testing.T) {
	for _, format := range []string{"files", "reftable"} {
		t.Run(format, func(t *testing.T) {
			t.Setenv("GIT_DEFAULT_REF_FORMAT", format)
			r := newRepo(t, map[string]string{"a.go": "package a\n"})
			r.run("switch", "-q", "-c", "other")
			r.write(map[string]string{"a.go": "package a // other\n"})
			r.commit()
			r.run("switch", "-q", "main")
			r.write(map[string]string{"a.go": "package a // main\n"})
			r.commit()
			want := func(want bool) {
				t.Helper()
				if got, err := r.CherryPicking(); err != nil || got != want {
					t.Errorf("CherryPicking: %v, %v, want %v", got, err, want)
				}
			}
			stopped := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir = r.Root
				if out, err := cmd.CombinedOutput(); err == nil {
					t.Fatalf("git %v found no conflict\n%s", args, out)
				}
			}
			want(false)
			stopped("cherry-pick", "other")
			want(true)
			r.run("cherry-pick", "--abort")
			want(false)
			stopped("rebase", "other")
			want(false)
			if sides, err := r.Sides(); err != nil || len(sides) != 2 || sides[1] != strings.TrimSpace(r.run("rev-parse", "main")) {
				t.Errorf("Sides: %v, %v, want HEAD and the commit of main", sides, err)
			}
			r.run("rebase", "--abort")
			// A merge has a file of its own in both formats, and is no cherry-pick.
			stopped("merge", "other")
			want(false)
			if heads, err := r.Heads(); err != nil || len(heads) != 2 {
				t.Errorf("Heads: %v, %v, want HEAD and the merged one", heads, err)
			}
		})
	}
}
