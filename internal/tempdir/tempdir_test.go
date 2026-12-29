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
