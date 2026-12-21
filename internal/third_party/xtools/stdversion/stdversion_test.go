package stdversion

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/txtar"
)

// TestUpstream runs upstream's test data, from the x/tools module golyze
// builds with, through the copy.
func TestUpstream(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/tools").Output()
	if err != nil {
		t.Fatalf("finding golang.org/x/tools: %v", err)
	}
	ar, err := txtar.ParseFile(filepath.Join(strings.TrimSpace(string(out)), "go/analysis/passes/stdversion/testdata/test.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, f := range ar.Files {
		name := filepath.Join(dir, f.Name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, f.Data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// One load shares the standard library's packages between the six, so
	// the later passes answer from the memo the earlier ones filled.
	analysistest.Run(t, dir, Analyzer,
		"example.com/basic",
		"example.com/despite",
		"example.com/mod20",
		"example.com/mod21",
		"example.com/mod22",
		"example.com/old",
	)
}
