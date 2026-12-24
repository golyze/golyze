package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Nix profile is a link into a store whose files all have the same
// modification time.
func TestBinaryIDBehindLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "golyze")
	id := func(version string) string {
		t.Helper()
		bin := filepath.Join(dir, version)
		if err := os.WriteFile(bin, []byte(version), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(bin, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(bin, link); err != nil {
			t.Fatal(err)
		}
		return binaryIDOf(link)
	}
	if first, second := id("v1"), id("v2"); first == second {
		t.Errorf("two builds behind one link have the same ID %q", first)
	}
}
