package pattern

import (
	"os"
	"path/filepath"
	"testing"
)

// A directory named with characters of a glob has its rules too.
func TestRuleDirWithGlobCharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a[b]")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.yaml"), []byte("message: m\nhint: h\npattern: f()\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rules, err := Load([]string{dir})
	if err != nil || len(rules) != 1 || len(Files([]string{dir})) != 1 {
		t.Errorf("Load: %d rules, %v; Files: %v", len(rules), err, Files([]string{dir}))
	}
}
