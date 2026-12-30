package driver

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
)

// TestReadersOf checks who reads the result of an analyzer: also through another one, and
// through the copies that a local analyzer takes.
func TestReadersOf(t *testing.T) {
	base := &analysis.Analyzer{Name: "base"}
	index := &analysis.Analyzer{Name: "index", Requires: []*analysis.Analyzer{base}}
	local := &analysis.Analyzer{Name: "local", Requires: []*analysis.Analyzer{index}}
	direct := &analysis.Analyzer{Name: "direct", Requires: []*analysis.Analyzer{base}}
	other := &analysis.Analyzer{Name: "other"}
	view := *base
	n := &node{run: []*analysis.Analyzer{base, &view, index, local, direct, other}, copyOf: map[*analysis.Analyzer]*analysis.Analyzer{&view: base}}
	if n.published(&view) != base {
		t.Error("a view does not lead to its original")
	}
	got := names(n.readersOf(base))
	slices.Sort(got)
	if want := []string{"direct", "index", "local"}; !slices.Equal(got, want) {
		t.Errorf("base is read by %v, want %v", got, want)
	}
}
