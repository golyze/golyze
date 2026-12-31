package linters

import (
	"io/fs"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/modernize"

	"github.com/golyze/golyze/internal/third_party/staticcheck/buildir"
)

// An entry for a rule that does not exist would leave it out without notice.
func TestPresetRulesExist(t *testing.T) {
	ids := slices.Clone(modern)
	for id := range recommended {
		ids = append(ids, id)
	}
	for _, id := range ids {
		c, err := Lookup(id)
		if err != nil {
			t.Error(err)
		} else if c.AlwaysOn {
			t.Errorf("%s is always on, and in no preset", id)
		} else if c.Style {
			t.Errorf("%s is a style rule, and golyze rule demote lowers only entries in files, not those of a preset", id)
		} else if c.Recommended() && c.Modern() {
			t.Errorf("%s is in both presets, and the later one in extends would decide about tests", id)
		}
	}
}

// internal/cli checks what golyze reports in the examples.
func TestRecommendedRulesHaveExamples(t *testing.T) {
	n := 0
	for id := range recommended {
		c, err := Lookup(id)
		if err != nil {
			t.Fatal(err)
		}
		if e := c.Example(); e == nil || e.Why == "" || e.Bad == "" || e.Good == "" {
			t.Errorf("internal/linters/examples/%s.txtar has to say why the code goes wrong, with files in bad/ and good/", id)
		}
	}
	err := fs.WalkDir(examples, ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return err
	})
	if err != nil || n != len(recommended) {
		t.Errorf("%d examples for %d rules: %v. Remove those of rules that are not in golyze:recommended", n, len(recommended), err)
	}
}

// A release of go fix that gets or loses an analyzer changes golyze:modern.
func TestModernHasWhatGoFixApplies(t *testing.T) {
	// Exported and in the suite, but not in go fix.
	left := []string{"importcomment", "reflecttypeassert", "slicesclip"}
	want := []string{"govet/hostport", "govet/inline"}
	for _, a := range modernize.Suite {
		if !slices.Contains(left, a.Name) {
			want = append(want, "modernize/"+a.Name)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(slices.Values(modern)); !slices.Equal(got, want) {
		t.Errorf("golyze:modern has\n\t%s\nwant\n\t%s", strings.Join(got, " "), strings.Join(want, " "))
	}
}

// TestRecommendedNeeds checks that each check of golyze:recommended that reads staticcheck's
// IR says which functions it needs. One that does not has the IR of all functions built,
// which makes a cold run about 10% slower.
func TestRecommendedNeeds(t *testing.T) {
	n := 0
	var reads func(a *analysis.Analyzer) bool
	reads = func(a *analysis.Analyzer) bool {
		found := a == buildir.Analyzer
		for _, r := range a.Requires {
			found = reads(r) || found
		}
		if found && a != buildir.Analyzer && !buildir.Told(a) {
			t.Errorf("%s does not say which functions it needs the IR of: see internal/third_party/staticcheck/needs.go", a.Name)
		}
		return found
	}
	for _, l := range All() {
		for _, c := range l.Checks {
			if c.Recommended() && reads(c.Analyzer) {
				n++
			}
		}
	}
	if n == 0 {
		t.Error("no check reads the IR")
	}
}
