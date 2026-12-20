package staticcheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/lint"
	"honnef.co/go/tools/analysis/lint/testutil"
	"honnef.co/go/tools/quickfix"
	"honnef.co/go/tools/simple"
	"honnef.co/go/tools/staticcheck"
	"honnef.co/go/tools/stylecheck"
)

// copied are the checks off the IR whose Run this package replaces; the
// test covers every check on the IR anyway.
var copied = map[string]bool{"QF1008": true, "QF1010": true, "QF1012": true, "S1008": true, "S1038": true, "SA1012": true}

// TestUpstream runs the upstream test data of every check this package
// changes: the copies, and every check that reads the IR. The data is
// copied out of the module cache, where go list refuses the go.mod overlay
// the upstream runner adds.
func TestUpstream(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "honnef.co/go/tools").Output()
	if err != nil {
		t.Fatalf("locating honnef.co/go/tools: %v", err)
	}
	mod := strings.TrimSpace(string(out))
	n := 0
	for _, set := range []struct {
		dir string
		as  []*lint.Analyzer
	}{{"staticcheck", staticcheck.Analyzers}, {"simple", simple.Analyzers}, {"stylecheck", stylecheck.Analyzers}, {"quickfix", quickfix.Analyzers}} {
		for _, a := range set.as {
			name := a.Analyzer.Name
			if !copied[name] && !requires(a.Analyzer, "buildir") {
				continue
			}
			n++
			t.Run(name, func(t *testing.T) {
				tmp := t.TempDir()
				src := filepath.Join(mod, set.dir, strings.ToLower(name), "testdata")
				if err := os.CopyFS(filepath.Join(tmp, "testdata"), os.DirFS(src)); err != nil {
					t.Fatal(err)
				}
				t.Chdir(tmp)
				testutil.Run(t, a)
			})
		}
	}
	if n < len(copied)+50 {
		t.Errorf("tested %d checks; expected the copies and the 50-odd checks on the IR", n)
	}
}

func requires(a *analysis.Analyzer, name string) bool {
	for _, r := range a.Requires {
		if r.Name == name || requires(r, name) {
			return true
		}
	}
	return false
}
