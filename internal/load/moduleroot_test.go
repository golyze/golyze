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
