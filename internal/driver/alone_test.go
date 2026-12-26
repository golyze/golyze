package driver

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

// TestAlone runs analyzers that keep state on many packages: those of a group see
// the state of their own package only, also when another analyzer that is not marked
// stands between them, while the rest go on beside them.
func TestAlone(t *testing.T) {
	var roots []*load.Package
	for i := range 12 {
		var imports []*load.Package
		if i%3 > 0 { // the facts of an import come first
			imports = roots[i-1 : i]
		}
		roots = append(roots, timerPackage(t, fmt.Sprintf("p%d", i), imports...))
	}
	synctest.Test(t, func(t *testing.T) {
		var now string // the state of the group
		most, running := 0, make(chan int, 1)
		running <- 0
		count := func(d int) {
			n := <-running + d
			most = max(most, n)
			running <- n
		}
		set := &analysis.Analyzer{Name: "set", FactTypes: []analysis.Fact{(*timerFact)(nil)}, Run: func(pass *analysis.Pass) (any, error) {
			if now != "" {
				t.Errorf("set runs on %s while the group is on %s", pass.Pkg.Path(), now)
			}
			now = pass.Pkg.Path()
			time.Sleep(time.Second)
			return nil, nil
		}}
		between := &analysis.Analyzer{Name: "between", Requires: []*analysis.Analyzer{set}, Run: func(*analysis.Pass) (any, error) {
			time.Sleep(time.Second)
			return nil, nil
		}}
		read := &analysis.Analyzer{Name: "read", Requires: []*analysis.Analyzer{between}, Run: func(pass *analysis.Pass) (any, error) {
			time.Sleep(time.Second)
			if now != pass.Pkg.Path() {
				t.Errorf("read runs on %s while the group is on %s", pass.Pkg.Path(), now)
			}
			now = ""
			return nil, nil
		}}
		other := &analysis.Analyzer{Name: "other", Run: func(*analysis.Pass) (any, error) {
			count(1)
			time.Sleep(time.Minute)
			count(-1)
			return nil, nil
		}}
		after := &analysis.Analyzer{Name: "after", Requires: []*analysis.Analyzer{read, other}, Run: func(*analysis.Pass) (any, error) { return nil, nil }}
		all := []*analysis.Analyzer{after, read, other}
		prepared := 0
		timerRun(t, roots, Options{
			Procs: 4, Analyzers: all,
			Alone:         map[*analysis.Analyzer]int{set: 7, read: 7},
			Reruns:        []Rerun{{Prepare: func() { prepared++ }, Analyzers: func(*load.Package) []*analysis.Analyzer { return all }}},
			RerunRequired: map[*analysis.Analyzer]bool{set: true, between: true, read: true, other: true},
		})
		if prepared != 1 {
			t.Errorf("prepared %d reruns, want 1", prepared)
		}
		if most < 3 {
			t.Errorf("at most %d runs of an analyzer without state at once, want 3 of the 4 processors or all", most)
		}
	})
}

// TestAloneGroups checks which analyzers take part in groups that Options.Alone does
// not name.
func TestAloneGroups(t *testing.T) {
	analyzer := func(name string, requires ...*analysis.Analyzer) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Requires: requires}
	}
	below := analyzer("below")
	one := analyzer("one", below)
	middle := analyzer("middle", one)
	two := analyzer("two", middle)
	three := analyzer("three", two)
	four := analyzer("four", three)
	five := analyzer("five", four)
	above := analyzer("above", five, below)
	got := aloneGroups(map[*analysis.Analyzer]int{one: 0, two: 0, three: 5, four: 0, five: 9}, nil, Closure([]*analysis.Analyzer{above}))
	for _, tc := range []struct {
		a    *analysis.Analyzer
		with *analysis.Analyzer // nil for none
	}{{below, nil}, {one, one}, {middle, one}, {two, one}, {three, one}, {four, one}, {five, five}, {above, nil}} {
		want := 0
		if tc.with != nil {
			if want = got[tc.with]; want == 0 {
				t.Errorf("%s is in no group", tc.with.Name)
			}
		}
		if got[tc.a] != want {
			t.Errorf("%s is in group %d, want %d", tc.a.Name, got[tc.a], want)
		}
	}
	if got[five] == got[one] {
		t.Error("five is in the group of one, which requires nothing of it")
	}
}
