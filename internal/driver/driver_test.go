package driver

import (
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/load"
)

// TestFactPrereqs checks that a run of a fact analyzer waits for the runs
// behind a dependency that does not run it: root x imports module
// dependency b, which runs no analyzers and imports root y.
func TestFactPrereqs(t *testing.T) {
	a := &analysis.Analyzer{Name: "a", FactTypes: []analysis.Fact{}}
	y := &load.Package{ID: "y"}
	b := &load.Package{ID: "b", Imports: []*load.Package{y}}
	z := &load.Package{ID: "z"}
	x := &load.Package{ID: "x", Imports: []*load.Package{b, z}}
	yRun, zRun := &task{}, &task{}
	nodes := map[*load.Package]*node{
		y: {actions: map[*analysis.Analyzer]*task{a: yRun}},
		b: {actions: map[*analysis.Analyzer]*task{}},
		z: {actions: map[*analysis.Analyzer]*task{a: zRun}},
	}
	got := newFactRuns(nodes).prereqs(x, a)
	if len(got) != 2 || !slices.Contains(got, yRun) || !slices.Contains(got, zRun) {
		t.Errorf("x waits for %d runs, want the runs on y (behind b) and z", len(got))
	}
}
