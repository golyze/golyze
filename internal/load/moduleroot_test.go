package load

import (
	"os"
	"path/filepath"
	"testing"
)

func TestModuleRoot(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"m/a/go.mod", "m/a/b", "m/nested/c"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, mod := range []string{"m", "m/nested"} {
		if err := os.WriteFile(filepath.Join(root, mod, "go.mod"), []byte("module example.com/m\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for dir, want := range map[string]string{"m": "m", "m/a": "m", "m/a/b": "m", "m/nested/c": "m/nested", ".": ""} {
		if want != "" {
			want = filepath.Join(root, want)
		}
		if got := ModuleRoot(filepath.Join(root, dir)); got != want {
			t.Errorf("ModuleRoot(%s) = %q, want %q", dir, got, want)
		}
	}
}

func TestWorkFile(t *testing.T) {
	root := t.TempDir()
	work, other := filepath.Join(root, "go.work"), filepath.Join(root, "other.work")
	dir := filepath.Join(root, "m", "a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(work, []byte("go 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for value, want := range map[string]string{"": work, "auto": work, "off": "", other: other} {
		t.Setenv("GOWORK", value)
		if got := WorkFile(dir); got != want {
			t.Errorf("WorkFile with GOWORK=%s = %q, want %q", value, got, want)
		}
	}
}
