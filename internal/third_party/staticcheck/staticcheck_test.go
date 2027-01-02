package staticcheck

import (
	"encoding/json"
	"errors"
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

	"github.com/golyze/golyze/internal/readers"
	"github.com/golyze/golyze/internal/third_party/staticcheck/buildir"
)

// ownData has the directories in testdata with what upstream's data of a check lacks:
// a generic instantiation that only the declared type completes, a call with "...", calls in
// defer and go statements, calls of generic functions that are not exported, a break in the
// last else, and golyze's own comments.
var ownData = map[string]string{"QF1011": "redundanttype", "ST1023": "redundanttype", "QF1003": "qf1003", "QF1012": "qf1012", "S1008": "s1008", "SA4023": "sa4023", "SA5012": "sa5012"}

// replacedData has the directories of upstream's data in whose place those in testdata
// are, since golyze's copy leaves out some fixes: of SA1016, those that act on signals
// which the call does not name, and of ST1018, those of raw strings.
var replacedData = map[string]string{"SA1016": "CheckUntrappableSignal", "ST1018": "CheckInvisibleCharacters"}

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
	// The data also goes through what a check does not need the IR of (needs.go).
	var tested *analysis.Analyzer
	build := buildir.Analyzer.Run
	defer func() { buildir.Analyzer.Run = build }()
	buildir.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		readers.Tell(pass.ResultOf, pass.Analyzer, readersFor(tested))
		return build(pass)
	}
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
				if instead := replacedData[name]; instead != "" {
					dir := filepath.Join(tmp, "testdata", "go1.0", instead)
					if err := errors.Join(os.RemoveAll(dir), os.CopyFS(dir, os.DirFS(filepath.Join("testdata", strings.ToLower(name))))); err != nil {
						t.Fatal(err)
					}
				}
				if own := ownData[name]; own != "" {
					if err := os.CopyFS(filepath.Join(tmp, "testdata"), os.DirFS(filepath.Join("testdata", own))); err != nil {
						t.Fatal(err)
					}
				}
				t.Chdir(tmp)
				tested = a.Analyzer
				testutil.Run(t, a)
			})
		}
	}
	if n < 150 {
		t.Errorf("tested %d checks; expected all 150-odd", n)
	}
}

// readersFor lists what reads the IR in a run of a alone.
func readersFor(a *analysis.Analyzer) (out readers.List) {
	reads := map[*analysis.Analyzer]bool{}
	var visit func(a *analysis.Analyzer) bool
	visit = func(a *analysis.Analyzer) bool {
		if a == buildir.Analyzer {
			return true
		}
		if _, ok := reads[a]; !ok {
			reads[a] = false
			for _, r := range a.Requires {
				if visit(r) {
					reads[a] = true
				}
			}
			if reads[a] {
				out = append(out, a)
			}
		}
		return reads[a]
	}
	visit(a)
	return out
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
