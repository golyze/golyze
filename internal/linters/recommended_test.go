package linters

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis/passes/modernize"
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
