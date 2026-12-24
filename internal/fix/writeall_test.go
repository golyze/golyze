package fix

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"an edited file to move", func(t *testing.T, at func(string) string) { write(t, at("a/old.yaml"), "x") }, "changed while golyze ran"},
		{"a file to move to", func(t *testing.T, at func(string) string) { write(t, at("a/new.yaml"), "x") }, "new.yaml exists already"},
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
			write(t, at("a/old.yaml"), "r")
			tc.spoil(t, at)
			before := contents(t, dir)
			err := WriteAll(dir, []File{{at("b.go"), []byte("b"), []byte("B")}, {at("a/a.go"), []byte("a"), []byte("A")}, {at("n/m/new"), nil, []byte("N")}}, []Move{{at("a/old.yaml"), at("a/new.yaml"), []byte("r")}})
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
			if after, want := contents(t, dir), map[string]string{".": dirs, "a": dirs, "n": dirs, "n/m": dirs, "a/a.go": "A", "b.go": "B", "n/m/new": "N", "a/new.yaml": "r"}; err != nil || !maps.Equal(after, want) {
				t.Errorf("%v, files %q, want %q", err, after, want)
			}
		})
	}
	t.Run("outside", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "x.go"), "x")
		if err := os.Mkdir(filepath.Join(dir, "in"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := WriteAll(filepath.Join(dir, "in"), []File{{filepath.Join(dir, "x.go"), []byte("x"), []byte("y")}}, nil); err == nil || !strings.Contains(err.Error(), "is outside") {
			t.Errorf("error %v", err)
		}
	})
	t.Run("only the case differs", func(t *testing.T) {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "Old.yaml"), "r")
		if err := WriteAll(dir, nil, []Move{{filepath.Join(dir, "Old.yaml"), filepath.Join(dir, "old.yaml"), []byte("r")}}); err != nil {
			t.Fatal(err)
		}
		if got := names(t, dir); got != "old.yaml" {
			t.Errorf("files: %s", got)
		}
	})
}
