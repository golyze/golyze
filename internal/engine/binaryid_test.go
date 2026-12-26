package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A CI job that restores golyze's cache installs golyze anew: the file has
// another modification time, and can have another path.
func TestBinaryIDOfGoExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "tool", "buildid", exe).Output()
	if err != nil {
		t.Skipf("go tool buildid: %v", err)
	}
	want := "go build ID " + strings.TrimSpace(string(out))
	if got := binaryIDOf(exe); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(copied, data, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := binaryIDOf(copied); got != want {
		t.Errorf("a copy has the ID %q, want %q", got, want)
	}
}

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

// A build can set the ID itself, to the same text for every build.
func TestBinaryIDOfFixedBuildID(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{"go.mod": "module example.com/fixed\n\ngo 1.24\n", "main.go": "package main\n\nfunc main() {}\n"}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	exe := filepath.Join(dir, "fixed")
	cmd := exec.Command("go", "build", "-ldflags=-buildid=fixed", "-o", exe, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("go build: %v\n%s", err, out)
	}
	if got := goBuildID(exe); got != "fixed" {
		t.Fatalf("the build has the ID %q, want fixed", got)
	}
	if got := binaryIDOf(exe); strings.Contains(got, "go build ID") || !strings.Contains(got, exe) {
		t.Errorf("got %q, want the path, the size and the modification time", got)
	}
}
