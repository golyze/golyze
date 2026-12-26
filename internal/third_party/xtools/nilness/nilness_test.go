package nilness

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// TestUpstream runs upstream's test data, from the x/tools module golyze
// builds with, through the copy.
func TestUpstream(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/tools").Output()
	if err != nil {
		t.Fatalf("finding golang.org/x/tools: %v", err)
	}
	src := filepath.Join(strings.TrimSpace(string(out)), "go/analysis/passes/nilness/testdata/src")
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "src"), os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, dir, Analyzer, "a", "b", "c", "d")
}

// TestNamedArrayPointer converts slices to named array pointer types and to
// type parameters, on which upstream panics.
func TestNamedArrayPointer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), Analyzer, "a")
}
