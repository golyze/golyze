package golyzemain

import (
	"bytes"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/engine"
)

type valueFact struct{}

func (valueFact) AFact() {}

func TestInvalidGoRules(t *testing.T) {
	counts, modules, rules := engine.GoRuleCounts, engine.GoRuleModules, engine.GoRules
	t.Cleanup(func() { engine.GoRuleCounts, engine.GoRuleModules, engine.GoRules = counts, modules, rules })
	rule := func(name string, edit ...func(*analysis.Analyzer)) *analysis.Analyzer {
		a := &analysis.Analyzer{Name: name, Doc: "doc", Run: func(*analysis.Pass) (any, error) { return nil, nil }}
		for _, f := range edit {
			f(a)
		}
		return a
	}
	requires := func(required ...*analysis.Analyzer) func(*analysis.Analyzer) {
		return func(a *analysis.Analyzer) { a.Requires = required }
	}
	first, second := rule("first"), rule("second")
	first.Requires, second.Requires = []*analysis.Analyzer{second}, []*analysis.Analyzer{first}
	twice := rule("twice")
	for _, tc := range []struct {
		name  string
		rules []*analysis.Analyzer
		want  string
	}{
		{"nil", []*analysis.Analyzer{nil}, "nil *Analyzer"},
		{"nil requirement", []*analysis.Analyzer{rule("a", requires(nil))}, "nil *Analyzer"},
		{"no Run", []*analysis.Analyzer{rule("a", func(a *analysis.Analyzer) { a.Run = nil })}, `analyzer "a" has nil Run`},
		{"no Doc", []*analysis.Analyzer{rule("a", func(a *analysis.Analyzer) { a.Doc = "" })}, `analyzer "a" is undocumented`},
		{"cycle", []*analysis.Analyzer{first}, "cycle detected involving the following analyzers:"},
		{"space in the name", []*analysis.Analyzer{rule("x y")}, `invalid analyzer name "x y": a Name has to be a Go identifier. Change it, for example to xy, then run golyze rule rename 'local/x y' local/xy` + "\n"},
		{"hyphen in the name", []*analysis.Analyzer{rule("no-exit")}, `invalid analyzer name "no-exit": a Name has to be a Go identifier. Change it, for example to noexit, then run golyze rule rename local/no-exit local/noexit` + "\n"},
		{"nothing valid in the name", []*analysis.Analyzer{rule("-")}, `invalid analyzer name "-"` + "\n"},
		{"hyphen in the name of a requirement, which has no ID", []*analysis.Analyzer{rule("a", requires(rule("my-helper")))}, `invalid analyzer name "my-helper"` + "\n"},
		{"nil fact type", []*analysis.Analyzer{rule("a", func(a *analysis.Analyzer) { a.FactTypes = []analysis.Fact{nil} })}, "analyzer a has nil FactType"},
		{"fact type that is no pointer", []*analysis.Analyzer{rule("a", func(a *analysis.Analyzer) { a.FactTypes = []analysis.Fact{valueFact{}} })}, "a: fact type golyzemain.valueFact is not a pointer"},
		{"listed twice", []*analysis.Analyzer{twice, twice}, "duplicate analyzer: twice"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The module before it is valid, so the message has to pick the second.
			engine.GoRuleCounts, engine.GoRuleModules = []int{1, len(tc.rules)}, []string{"/repo/ok", "/repo/bad"}
			var stdout, stderr bytes.Buffer
			code := Main([]string{"run"}, &stdout, &stderr, append([]*analysis.Analyzer{rule("ok")}, tc.rules...))
			want := "golyze: the Go rules of /repo/bad: " + tc.want
			if code != 2 || stdout.Len() > 0 || !bytes.HasPrefix(stderr.Bytes(), []byte(want)) {
				t.Errorf("exit %d, stdout %q, stderr %q, want 2 and %q", code, &stdout, &stderr, want)
			}
		})
	}
	t.Run("one analyzer in two modules", func(t *testing.T) {
		engine.GoRuleCounts = []int{1, 1}
		if err := validateRules([]*analysis.Analyzer{twice, twice}); err != nil {
			t.Error(err)
		}
	})
}
