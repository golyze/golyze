package cli

import (
	"bytes"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/report"
)

// Each case is a chain of packages, each of which imports the one before. Some
// of the fixes break their own package or one above it, and exactly those are
// to be left out.
func TestFixerIsolates(t *testing.T) {
	for seed := range uint64(300) {
		rnd := rand.New(rand.NewPCG(seed, 0))
		packages, rules := 1+rnd.IntN(5), 1+rnd.IntN(6)
		root := t.TempDir()
		dir := func(p int) string { return filepath.Join(root, fmt.Sprint("p", p)) }
		file := func(p int) string { return filepath.Join(dir(p), "a.go") }
		breaks := map[string]int{} // the package that the fix of a rule in a package breaks
		var issues []report.Issue
		for p := range packages {
			if err := os.Mkdir(dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file(p), make([]byte, rules), 0o644); err != nil {
				t.Fatal(err)
			}
			for r := range rules {
				if rnd.IntN(3) == 0 {
					continue
				}
				is := report.Issue{Rule: fmt.Sprint("r", r), Level: "error"}
				is.Pos.Filename = file(p)
				is.SetFix(&report.Fix{Safe: true, Edits: []report.Edit{{File: file(p), Start: r, End: r + 1, Text: "x"}}})
				issues = append(issues, is)
				if rnd.IntN(5) == 0 {
					breaks[fmt.Sprintf("r%d in p%d", r, p)] = p + rnd.IntN(packages-p)
				}
			}
		}
		var left []string
		var stderr bytes.Buffer
		f := &fixer{stderr: &stderr, start: time.Now(), disk: map[string][]byte{}, now: map[string][]byte{}, dropped: map[ruleIn]bool{}}
		f.lint = func(edited map[string][]byte) (*passResult, error) {
			broken := map[int]bool{}
			// What was not fixed yet is found again.
			res := &passResult{Fixes: map[int]*report.Fix{}, Issues: slices.DeleteFunc(slices.Clone(issues), func(is report.Issue) bool {
				e := is.Fix().Edits[0]
				return edited[e.File] != nil && edited[e.File][e.Start] == 'x'
			})}
			for p := range packages {
				for r := range rules {
					if at, ok := breaks[fmt.Sprintf("r%d in p%d", r, p)]; ok && edited[file(p)] != nil && edited[file(p)][r] == 'x' {
						broken[at] = true
					}
				}
			}
			for i, is := range res.Issues {
				res.Fixes[i] = is.Fix()
			}
			for p := range packages {
				pkg := engine.Package{ID: fmt.Sprint("p", p), Path: fmt.Sprint("p", p), Dir: dir(p), Root: true, Untyped: broken[p]}
				if p > 0 {
					pkg.Imports = []string{fmt.Sprint("p", p-1)}
				}
				res.Packages = append(res.Packages, pkg)
			}
			return res, nil
		}
		if err := f.run(issues); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		for line := range strings.Lines(stderr.String()) {
			if fix, ok := strings.CutPrefix(line, "golyze: the fixes of "); ok {
				fix, _, _ = strings.Cut(fix, " are left out")
				left = append(left, fix)
			}
		}
		slices.Sort(left)
		if want := slices.Sorted(maps.Keys(breaks)); !slices.Equal(left, want) {
			t.Errorf("seed %d: left out %q, want %q", seed, left, want)
		}
		if res, _ := f.lint(f.now); slices.ContainsFunc(res.Packages, func(p engine.Package) bool { return p.Untyped }) {
			t.Errorf("seed %d: the result does not type-check", seed)
		}
	}
}
