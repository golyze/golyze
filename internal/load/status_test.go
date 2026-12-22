package load

import (
	"os"
	"path/filepath"
	"testing"
)

// A file name with a line break does not decide the status of another file.
func TestFileStatusForgedName(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":          "module example.com/m\n\ngo 1.25\n",
		"f.go":            "package m\n",
		"a\nignored f.go": "//go:build never\n\npackage m\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	excluded, problem, err := FileStatus(Options{Dir: dir, Patterns: []string{"."}}, "f.go")
	if excluded || problem != "" || err != nil {
		t.Errorf("excluded %v, problem %q, %v", excluded, problem, err)
	}
}
