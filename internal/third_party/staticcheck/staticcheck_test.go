package staticcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"honnef.co/go/tools/analysis/lint"
	"honnef.co/go/tools/analysis/lint/testutil"
	"honnef.co/go/tools/quickfix/qf1008"
	"honnef.co/go/tools/quickfix/qf1010"
	"honnef.co/go/tools/quickfix/qf1012"
	"honnef.co/go/tools/simple/s1008"
	"honnef.co/go/tools/simple/s1038"
	"honnef.co/go/tools/staticcheck/sa1012"
)

// TestUpstream runs each check's upstream test data against the copy
// installed by this package. The data is copied out of the module cache,
// where go list refuses the go.mod overlay the upstream runner adds.
func TestUpstream(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "honnef.co/go/tools").Output()
	if err != nil {
		t.Fatalf("locating honnef.co/go/tools: %v", err)
	}
	mod := strings.TrimSpace(string(out))
	for dir, a := range map[string]*lint.Analyzer{
		"quickfix/qf1008":    qf1008.SCAnalyzer,
		"quickfix/qf1010":    qf1010.SCAnalyzer,
		"quickfix/qf1012":    qf1012.SCAnalyzer,
		"simple/s1008":       s1008.SCAnalyzer,
		"simple/s1038":       s1038.SCAnalyzer,
		"staticcheck/sa1012": sa1012.SCAnalyzer,
	} {
		t.Run(a.Analyzer.Name, func(t *testing.T) {
			tmp := t.TempDir()
			if err := os.CopyFS(filepath.Join(tmp, "testdata"), os.DirFS(filepath.Join(mod, dir, "testdata"))); err != nil {
				t.Fatal(err)
			}
			t.Chdir(tmp)
			testutil.Run(t, a)
		})
	}
}
