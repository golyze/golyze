package engine

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestConfigsBelowLeavesOutTheModuleCache(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":           "module example.com/m\n",
		"sub/.golyze.yaml": "",
		"gopath/pkg/mod/example.com/dep@v1.0.0/.golyze.yaml": "",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOMODCACHE", "")
	t.Setenv("GOENV", "off")
	t.Setenv("GOPATH", filepath.Join(dir, "gopath"))
	want := []string{filepath.Join(dir, "sub", ".golyze.yaml")}
	if got := ConfigsBelow(dir); !slices.Equal(got, want) {
		t.Errorf("ConfigsBelow = %q, want %q", got, want)
	}
}
