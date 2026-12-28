package staticcheck

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"honnef.co/go/tools/analysis/lint"
	"honnef.co/go/tools/analysis/lint/testutil"
	"honnef.co/go/tools/quickfix"
	"honnef.co/go/tools/simple"
	"honnef.co/go/tools/staticcheck"
	"honnef.co/go/tools/stylecheck"
)

// ownData has the directories in testdata with what upstream's data of a check lacks:
// a generic instantiation that only the declared type completes, and a call with "...".
var ownData = map[string]string{"QF1011": "redundanttype", "ST1023": "redundanttype", "QF1012": "qf1012"}

// TestUpstream runs the upstream test data of every check: the copies,
// the checks on the IR, and the others, which golyze's copy of the module
// (internal/third_party/honnef) changes through the pattern matcher. The
// data comes from the upstream module in the module cache, since the copy
// holds no test data, and is copied out of it, where go list refuses the
// go.mod overlay the upstream runner adds.
func TestUpstream(t *testing.T) {
	if testing.Short() {
		t.Skip("runs every check's test data")
	}
	mod := upstreamDir(t)
	n := 0
	for _, set := range []struct {
		dir string
		as  []*lint.Analyzer
	}{{"staticcheck", staticcheck.Analyzers}, {"simple", simple.Analyzers}, {"stylecheck", stylecheck.Analyzers}, {"quickfix", quickfix.Analyzers}} {
		for _, a := range set.as {
			name := a.Analyzer.Name
			n++
			t.Run(name, func(t *testing.T) {
				tmp := t.TempDir()
				src := filepath.Join(mod, set.dir, strings.ToLower(name), "testdata")
				if err := os.CopyFS(filepath.Join(tmp, "testdata"), os.DirFS(src)); err != nil {
					t.Fatal(err)
				}
				if name == "SA1019" || name == "SA5008" {
					// The runner overlays a go.mod for these checks' go1.0
					// data, which the go command cannot hash in a copy;
					// upstream's matcher fails there the same way.
					_ = os.RemoveAll(filepath.Join(tmp, "testdata", "go1.0"))
				}
				if name == "SA1016" {
					// golyze's copy leaves out some of upstream's fixes, which act on
					// signals that the call does not name.
					dir := filepath.Join(tmp, "testdata", "go1.0", "CheckUntrappableSignal")
					if err := errors.Join(os.RemoveAll(dir), os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "sa1016")))); err != nil {
						t.Fatal(err)
					}
				}
				if own := ownData[name]; own != "" {
					if err := os.CopyFS(filepath.Join(tmp, "testdata"), os.DirFS(filepath.Join("testdata", own))); err != nil {
						t.Fatal(err)
					}
				}
				t.Chdir(tmp)
				testutil.Run(t, a)
			})
		}
	}
	if n < 150 {
		t.Errorf("tested %d checks; expected all 150-odd", n)
	}
}

// upstreamDir downloads the version of honnef.co/go/tools that golyze's
// copy replaces and returns its directory.
func upstreamDir(t *testing.T) string {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Version}}", "honnef.co/go/tools").Output()
	if err != nil {
		t.Fatalf("reading the version of honnef.co/go/tools: %v", err)
	}
	out, err = exec.Command("go", "mod", "download", "-json", "honnef.co/go/tools@"+strings.TrimSpace(string(out))).Output()
	if err != nil {
		t.Fatalf("downloading honnef.co/go/tools: %v: %s", err, out)
	}
	var m struct{ Dir string }
	if err := json.Unmarshal(out, &m); err != nil || m.Dir == "" {
		t.Fatalf("reading go mod download's output: %v: %s", err, out)
	}
	return m.Dir
}
