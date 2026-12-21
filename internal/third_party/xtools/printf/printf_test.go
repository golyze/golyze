package printf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

// TestUpstream runs upstream's test data, from the x/tools module golyze
// builds with, through the copy. The w package is left out as upstream
// leaves it out below go1.27.
func TestUpstream(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "golang.org/x/tools").Output()
	if err != nil {
		t.Fatalf("finding golang.org/x/tools: %v", err)
	}
	src := filepath.Join(strings.TrimSpace(string(out)), "go/analysis/passes/printf/testdata/src")
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "src"), os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	if err := Analyzer.Flags.Set("funcs", "Warn,Warnf"); err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, dir, Analyzer,
		"a", "b", "nofmt", "nonconst", "typeparams", "issue62595", "issue68744", "issue70572", "issue72850", "issue76616", "issue77638")
}
