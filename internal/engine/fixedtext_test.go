package engine

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInside(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	if err := os.MkdirAll(at("cache/m@v1/pkg"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(at("cache"), at("link")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"cache": true, "cache/m@v1/pkg": true, "link/m@v1": true, ".": false, "cache-2": false} {
		if got := inside(at(name), at("cache")); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	if inside(dir, "") {
		t.Error("without a cache")
	}
}
