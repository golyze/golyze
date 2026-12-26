package engine

import (
	"reflect"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/inspect"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/rulescan"
)

func TestStatefulRules(t *testing.T) {
	got := StatefulRules([]rulescan.Stateful{
		{Module: "b", Rule: 1, Group: 4, Writes: []string{"w"}},
		{Module: "c", Rule: -1, Group: 5, Writes: []string{"v"}},
		{Module: "elsewhere", Rule: 0},
	}, []string{"a", "b", "c"}, []int{3, 2, 2})
	want := []StatefulRule{{4, 4, []string{"w"}}, {5, 5, []string{"v"}}, {6, 5, []string{"v"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestStatefulGroups checks which analyzers run on one package at a time for the
// rules that keep state: those that a rule requires do too, but for golyze's own.
func TestStatefulGroups(t *testing.T) {
	rules, stateful := GoRules, GoRulesStateful
	t.Cleanup(func() { GoRules, GoRulesStateful = rules, stateful })
	helper := &analysis.Analyzer{Name: "helper", Requires: []*analysis.Analyzer{inspect.Analyzer}}
	rule := func(name string, requires ...*analysis.Analyzer) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Requires: requires}
	}
	one, two := rule("one", helper, buildssa.Analyzer), rule("two", helper)
	three, off, plain := rule("three"), rule("off", helper), rule("plain", buildssa.Analyzer)
	GoRules = []*analysis.Analyzer{one, two, three, off, plain}
	GoRulesStateful = []StatefulRule{{0, 0, []string{"a.go:1: x", "a.go:2: x"}}, {2, 2, []string{"c.go:1: x"}}, {1, 1, []string{"b.go:1: x"}}, {3, 2, []string{"d.go:1: x"}}}
	local := &linters.Linter{Name: "local"}
	var checks []*linters.Check
	for _, a := range []*analysis.Analyzer{one, two, three, plain} {
		checks = append(checks, &linters.Check{Name: a.Name, Analyzer: a, Linter: local})
	}
	alone, reasons := statefulGroups(checks)
	if len(alone) != 4 || alone[one] != alone[two] || alone[one] != alone[helper] || alone[three] == alone[one] {
		t.Errorf("groups %v, want one with one, two and helper, and one with three", alone)
	}
	want := `local/one runs on one package at a time: a.go:1: x, and in 1 more place
local/three runs on one package at a time: c.go:1: x
local/two runs on one package at a time: b.go:1: x`
	if got := strings.Join(reasons, "\n"); got != want {
		t.Errorf("log\n%s\nwant\n%s", got, want)
	}
	if alone, reasons := statefulGroups(nil); alone != nil || reasons != nil {
		t.Errorf("without a Go rule: %v, %q", alone, reasons)
	}
}
