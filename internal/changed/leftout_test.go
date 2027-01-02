package changed

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
)

// No answer of git is not the answer that nothing is left out.
func TestLeftOutWithoutGit(t *testing.T) {
	entry := func(file string) baseline.Entry {
		return baseline.Entry{Dir: "a", Decl: "F", Rule: "govet/printf"}.In(file)
	}
	want := func(module, file string, known bool) {
		t.Helper()
		hidden, err := LeftOutOf(module).Has(module, entry(file))
		if hidden || (err == nil) != known {
			t.Errorf("%s in %s: %v, %v; want it known: %v", file, module, hidden, err, known)
		}
		if got := NewLeftOutFiles().Absent(module, entry(file)); got == known {
			t.Errorf("%s in %s: absent %v", file, module, got)
		}
	}
	r := newRepo(t, map[string]string{"m/go.mod": "module m\n", "m/a/a.go": "package a\n"})
	linked := filepath.Join(t.TempDir(), "linked")
	r.run("worktree", "add", "-q", "--detach", linked)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, ".git"), 0o755); err != nil { // git passes over it
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	for _, top := range []string{r.Root, linked} {
		want(filepath.Join(top, "m"), "gone.go", false)
		want(filepath.Join(top, "m"), "a.go", true)
	}
	want(outside, "gone.go", true)
	t.Setenv("GIT_DIR", filepath.Join(r.Root, ".git"))
	want(outside, "gone.go", false)
}
