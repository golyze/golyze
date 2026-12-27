package lettercase

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
)

func TestLetterCaseOfNames(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Api", "v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Api", "v1", "é.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	caseless := lettercasetest.Finds(t, filepath.Join(root, "aPI"))
	for arg, want := range map[string]string{
		"Api/v1": "Api/v1", "./Api//v1/": "./Api//v1/", "../x": "../x", "...": "...", "Api/v1/é.go": "Api/v1/é.go",
		"api/V1/É.go": "Api/v1/é.go", "./api/...": "./Api/...", "./api/v...": "./Api/v...", "api/../API/none/V1": "Api/../Api/none/V1",
		"api/v1:3": "Api/v1:3",
	} {
		if got := Target(root, arg); got != want && (caseless || got != arg) {
			t.Errorf("Target(%q) = %q, want %q", arg, got, want)
		}
		if got, want := Target("/", filepath.Join(root, arg)), filepath.Join(root, want); got != want && caseless {
			t.Errorf("Target of the absolute path %q, want %q", got, want)
		}
	}
	if got := OnDisk(filepath.Join(root, "Api", "v1", "é.go")); got != filepath.Join(root, "Api", "v1", "é.go") {
		t.Errorf("OnDisk = %q", got)
	}
	for path, want := range map[string]bool{".": true, "Api/v1": true, "api/v1": false, "Api/V1": false, "Api/none": false} {
		if got := Exact(root, path); got != want {
			t.Errorf("Exact(%q) = %v", path, got)
		}
	}
}
