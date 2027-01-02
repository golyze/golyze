package fix

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	write(t, at("go.mod"), "module m\n")
	write(t, at("a.go"), "a")
	write(t, at("sub/b.go"), "b")
	if err := os.Chmod(at("a.go"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := []File{{Name: at("a.go"), Before: []byte("a"), After: []byte("A")}, {Name: at("sub/b.go"), Before: []byte("b"), After: []byte("B")}}
	if err := WriteAll(Batch{Files: files, InnerLinks: true}); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(at("a.go"))
	b, _ := os.ReadFile(at("sub/b.go"))
	if string(a)+string(b) != "AB" {
		t.Errorf("wrote %q and %q", a, b)
	}
	if fi, err := os.Stat(at("a.go")); err != nil || runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, %v", fi.Mode(), err)
	}
	if got := names(t, dir) + "; " + names(t, at("sub")); got != "a.go go.mod sub; b.go" {
		t.Errorf("files: %s", got)
	}
}

// A problem with one file leaves all of them as they are, with nothing beside
// them.
func TestWriteAllOrNothing(t *testing.T) {
	for name, tc := range map[string]struct {
		spoil func(t *testing.T, dir, file string)
		want  string
	}{
		"changed": {func(t *testing.T, _, file string) { write(t, file, "x") }, "changed while golyze ran"},
		"gone": {func(t *testing.T, _, file string) {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}, "no such file"},
		"read-only": {func(t *testing.T, _, file string) {
			if os.Getuid() == 0 {
				t.Skip("root writes any file")
			}
			if err := os.Chmod(file, 0o444); err != nil {
				t.Fatal(err)
			}
		}, "permission denied"},
		"a link": {func(t *testing.T, dir, file string) {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(dir, "other"), "b")
			if err := os.Symlink("other", file); err != nil {
				t.Fatal(err)
			}
		}, "is no regular file"},
		"a directory that links out of the module": {func(t *testing.T, dir, file string) {
			outside := t.TempDir()
			write(t, filepath.Join(outside, "b.go"), "b")
			if err := os.RemoveAll(filepath.Dir(file)); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Dir(file)); err != nil {
				t.Fatal(err)
			}
		}, "escapes"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "sub", "b.go")
			write(t, filepath.Join(dir, "go.mod"), "module m\n")
			write(t, a, "a")
			write(t, b, "b")
			tc.spoil(t, dir, b)
			err := WriteAll(Batch{Files: []File{{Name: a, Before: []byte("a"), After: []byte("A")}, {Name: b, Before: []byte("b"), After: []byte("B")}}, InnerLinks: true})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "golyze-fix") {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			if got, _ := os.ReadFile(a); string(got) != "a" {
				t.Errorf("a.go is %q", got)
			}
			if got := names(t, dir) + names(t, filepath.Dir(b)); strings.Contains(got, "golyze-fix") {
				t.Errorf("left behind: %s", got)
			}
		})
	}
}

// closeDir keeps new files out of a directory until the test ends.
func closeDir(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("this user writes to any directory")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// A file that is saved while golyze prepares the others keeps what was saved.
func TestReplaceAfterAnEdit(t *testing.T) {
	// The clock of a file system can be coarse, so that a file saved twice has
	// one time.
	for name, tc := range map[string]struct {
		later, other bool // the time of the file, and whether it is another one
		saved        string
	}{
		"at a later time": {later: true, saved: "b"},
		"in another size": {saved: "bb"},
		"as another file": {other: true, saved: "b"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "a.go")
			write(t, file, "a")
			fi, err := os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			r, err := prepare(root, "a.go", File{Name: file, Before: []byte("a"), After: []byte("A")})
			if err != nil {
				t.Fatal(err)
			}
			if tc.other {
				// The old one stays, or the new one can get its number.
				if err := os.Rename(file, filepath.Join(dir, "old")); err != nil {
					t.Fatal(err)
				}
			}
			write(t, file, tc.saved)
			at := fi.ModTime()
			if tc.later {
				at = at.Add(time.Minute)
			}
			if err := os.Chtimes(file, at, at); err != nil {
				t.Fatal(err)
			}
			if err := r.replace(); err == nil || !strings.Contains(err.Error(), "changed while golyze ran") {
				t.Errorf("error %v", err)
			}
			r.discard()
			if got, err := os.ReadFile(file); err != nil || string(got) != tc.saved {
				t.Errorf("%q, %v", got, err)
			}
			if got := names(t, dir); strings.Contains(got, "golyze-fix") {
				t.Errorf("files: %s", got)
			}
		})
	}
}
