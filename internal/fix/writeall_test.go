package fix

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if rel = filepath.ToSlash(rel); !d.Type().IsRegular() {
			out[rel] = d.Type().String()
			return nil
		}
		data, err := os.ReadFile(path)
		out[rel] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWriteAll(t *testing.T) {
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, at func(string) string)
		want  string // in the error, or "" when all is written
	}{
		{"all", func(*testing.T, func(string) string) {}, ""},
		{"an edited file", func(t *testing.T, at func(string) string) { write(t, at("a/a.go"), "x") }, "changed while golyze ran"},
		{"an edited file that golyze leaves as it is", func(t *testing.T, at func(string) string) { write(t, at("same"), "x") }, "changed while golyze ran"},
		{"a file to remove in a directory that nobody can write", func(t *testing.T, at func(string) string) { closeDir(t, at("old")) }, "permission denied"},
		{"a new file that is there", func(t *testing.T, at func(string) string) { write(t, at("n/m/new"), "x") }, "exists already"},
		{"a file for a directory", func(t *testing.T, at func(string) string) { write(t, at("n"), "x") }, "is no directory"},
		{"a link to a directory", func(t *testing.T, at func(string) string) {
			if err := os.Rename(at("a"), at("real")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("real", at("a")); err != nil {
				t.Skip(err)
			}
		}, "writes through no symbolic link"},
		{"a link to a file", func(t *testing.T, at func(string) string) {
			if err := os.Rename(at("a/a.go"), at("a/real")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("real", at("a/a.go")); err != nil {
				t.Skip(err)
			}
		}, "no regular file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
			write(t, at("a/a.go"), "a")
			write(t, at("b.go"), "b")
			write(t, at("old/gone"), "g")
			write(t, at("same"), "s")
			if err := os.Link(at("same"), at("linked")); err != nil {
				t.Skip(err)
			}
			tc.spoil(t, at)
			before := contents(t, dir)
			err := WriteAll(Batch{Top: dir, Files: []File{
				{Name: at("b.go"), Before: []byte("b"), After: []byte("B")},
				{Name: at("same"), Before: []byte("s"), After: []byte("s")},
				{Name: at("old/gone"), Before: []byte("g"), Remove: true},
				{Name: at("a/a.go"), Before: []byte("a"), After: []byte("A")},
				{Name: at("n/m/new"), After: []byte("N")},
			}})
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error %v, want one with %q", err, tc.want)
				}
				if after := contents(t, dir); !maps.Equal(before, after) {
					t.Errorf("files %q, want %q", after, before)
				}
				return
			}
			dirs := os.ModeDir.String()
			if after, want := contents(t, dir), map[string]string{".": dirs, "a": dirs, "n": dirs, "n/m": dirs, "old": dirs, "a/a.go": "A", "b.go": "B", "linked": "s", "n/m/new": "N", "same": "s"}; err != nil || !maps.Equal(after, want) {
				t.Errorf("%v, files %q, want %q", err, after, want)
			}
			same, err := os.Stat(at("same"))
			if err != nil {
				t.Fatal(err)
			}
			if linked, err := os.Stat(at("linked")); err != nil || !os.SameFile(same, linked) {
				t.Errorf("the file without a change is no longer a link to the other: %v", err)
			}
		})
	}
	t.Run("a failure after some were written", func(t *testing.T) {
		dir := t.TempDir()
		at := func(name string) string { return filepath.Join(dir, name) }
		write(t, at("a"), "a")
		write(t, at("gone"), "g")
		write(t, at("emptied"), "e")
		for _, name := range []string{"a", "gone"} {
			if err := os.Chmod(at(name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		before := contents(t, dir)
		// The second new file finds the first one in its place.
		err := WriteAll(Batch{Top: dir, Files: []File{
			{Name: at("a"), Before: []byte("a"), After: []byte("A")},
			{Name: at("gone"), Before: []byte("g"), Remove: true},
			{Name: at("emptied"), Before: []byte("e")},
			{Name: at("n/new"), After: []byte("1")},
			{Name: at("n/new"), After: []byte("2")},
		}})
		if _, ok := errors.AsType[*ExistsError](err); !ok {
			t.Errorf("error %v", err)
		}
		if after := contents(t, dir); !maps.Equal(before, after) {
			t.Errorf("files %q, want %q", after, before)
		}
		for _, name := range []string{"a", "gone"} {
			if fi, err := os.Stat(at(name)); err != nil || fi.Mode().Perm() != 0o755 {
				t.Errorf("%s: mode %v, %v", name, fi.Mode(), err)
			}
		}
	})
	t.Run("what cannot be put back is named", func(t *testing.T) {
		dir := t.TempDir()
		at := func(name string) string { return filepath.Join(dir, name) }
		write(t, at("a"), "a")
		write(t, at("b"), "b")
		write(t, at("c"), "c")
		// Someone saves the second file and a new one, which are written, and
		// the third, which is not yet.
		n := 0
		wrote = func() {
			if n++; n == 3 {
				write(t, at("b"), "saved")
				write(t, at("new"), "saved new")
				write(t, at("c"), "saved too")
			}
		}
		defer func() { wrote = func() {} }()
		err := WriteAll(Batch{Top: dir, Files: []File{
			{Name: at("a"), Before: []byte("a"), After: []byte("A")},
			{Name: at("b"), Before: []byte("b"), After: []byte("B")},
			{Name: at("new"), After: []byte("N")},
			{Name: at("c"), Before: []byte("c"), After: []byte("C")},
		}})
		left, ok := errors.AsType[*LeftError](err)
		if !ok || !slices.Equal(left.Files, []string{at("b"), at("new")}) {
			t.Fatalf("error %v, left %v", err, left)
		}
		for _, name := range []string{"b", "new", "c"} {
			if !strings.Contains(err.Error(), at(name)+" changed") {
				t.Errorf("error %v does not say that %s changed", err, name)
			}
		}
		if got, want := contents(t, dir), map[string]string{".": os.ModeDir.String(), "a": "a", "b": "saved", "c": "saved too", "new": "saved new"}; !maps.Equal(got, want) {
			t.Errorf("files %q, want %q", got, want)
		}
	})
	t.Run("a new file has the mode of any new file", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "other"), "")
		name := filepath.Join(dir, "new")
		if err := WriteAll(Batch{Top: dir, Files: []File{{Name: name, After: []byte("N")}}}); err != nil {
			t.Fatal(err)
		}
		var modes []fs.FileMode
		for _, name := range []string{name, filepath.Join(dir, "other")} {
			fi, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			modes = append(modes, fi.Mode())
		}
		if modes[0] != modes[1] {
			t.Errorf("mode %v, want %v", modes[0], modes[1])
		}
	})
	t.Run("a read-only file", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("root writes any file")
		}
		dir := t.TempDir()
		name := filepath.Join(dir, "a")
		write(t, name, "a")
		if err := os.Chmod(name, 0o444); err != nil {
			t.Fatal(err)
		}
		f := File{Name: name, Before: []byte("a"), After: []byte("A")}
		if err := WriteAll(Batch{Top: dir, Files: []File{f}}); !errors.Is(err, fs.ErrPermission) || !strings.Contains(err.Error(), name) {
			t.Errorf("error %v", err)
		}
		f.ReadOnly = true
		if err := WriteAll(Batch{Top: dir, Files: []File{f}}); err != nil {
			t.Error(err)
		}
		if got := contents(t, dir)["a"]; got != "A" {
			t.Errorf("a is %q", got)
		}
	})
	t.Run("outside", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "x.go"), "x")
		if err := os.Mkdir(filepath.Join(dir, "in"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := WriteAll(Batch{Top: filepath.Join(dir, "in"), Files: []File{{Name: filepath.Join(dir, "x.go"), Before: []byte("x"), After: []byte("y")}}}); err == nil || !strings.Contains(err.Error(), "is outside") {
			t.Errorf("error %v", err)
		}
	})
}

// A fix can leave no text of a file, which then stays, empty.
func TestWriteAllAfterAFixThatLeavesNoText(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "a.txt")
	write(t, name, "a\n")
	files, _, err := apply(os.ReadFile, fixesIn(t, name, "a\n", [][]change{{{"", "a\n", ""}}}))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if err := WriteAll(Batch{Top: dir, Files: files}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(name); err != nil || len(got) != 0 {
		t.Errorf("%q, %v", got, err)
	}
}

// TestWriteAllAfterAKill has files next to those to write that a golyze which was killed
// left, and one that another golyze is about to rename.
func TestWriteAllAfterAKill(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	left, young := "a/"+tempName(), "a/"+tempName()
	for _, name := range []string{"a/a.go", left, young, "a/.golyze-fix-notes", "a/" + tempName() + "/x", "b/" + tempName()} {
		write(t, at(name), "a")
		if name != young {
			old := time.Now().Add(-2 * time.Hour)
			if err := os.Chtimes(at(name), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := contents(t, dir)
	want["a/a.go"] = "A"
	delete(want, left)
	if err := WriteAll(Batch{Top: dir, Files: []File{{Name: at("a/a.go"), Before: []byte("a"), After: []byte("A")}}}); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, dir); !maps.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
