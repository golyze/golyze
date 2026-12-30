package tempdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMkdirIn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")
	name := filepath.Join(dir, "a", "b")
	if err := MkdirIn(dir, name); err == nil {
		t.Error("no error without the directory")
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Fatal("it made the directory again")
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MkdirIn(dir, name); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(name); err != nil || !fi.IsDir() {
		t.Error(fi, err)
	}
}

func TestOwn(t *testing.T) {
	parent := t.TempDir()
	t.Setenv("TMPDIR", parent)
	t.Setenv("GOTMPDIR", "")
	dir, remove, err := Own("own-", func() {})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(dir) != parent || os.TempDir() != dir || os.Getenv("GOTMPDIR") != dir {
		t.Errorf("%s: TMPDIR %s, GOTMPDIR %s", dir, os.TempDir(), os.Getenv("GOTMPDIR"))
	}
	remove()
	if got, set := os.LookupEnv("GOTMPDIR"); os.TempDir() != parent || got != "" || !set {
		t.Errorf("after: TMPDIR %s, GOTMPDIR %q, %v", os.TempDir(), got, set)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the directory is left")
	}
}
