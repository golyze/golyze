package findings

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

var rules = []string{"a/one", "a/two", "b/three"}

func run(fs ...Finding) Run {
	return Run{Output: &Output{Rules: rules, Findings: fs}}
}

func twice(r Run) []Run { return []Run{r, r} }

func at(rule string, line int, text string) Finding {
	return Finding{Rule: rule, File: "x.go", Line: line, Text: text}
}

func TestCompare(t *testing.T) {
	one, two, three := at("a/one", 1, "one"), at("a/two", 2, "two"), at("b/three", 3, "three")
	only := func(names []string, fs ...Finding) Run {
		return Run{Output: &Output{Rules: names, Findings: fs}}
	}
	for _, tt := range []struct {
		name       string
		base, head []Run
		repeats    []Repeat
		want       Comparison
	}{
		{
			name: "no difference",
			base: twice(run(one, two)), head: twice(run(two, one)),
			want: Comparison{Seen: map[string]int{"a/one": 1, "a/two": 1}, Unseen: []string{"b/three"}},
		},
		{
			name: "new and lost",
			base: twice(run(one, two, two)), head: twice(run(two, three, at("a/one", 1, "one"), at("a/one", 9, "one"))),
			want: Comparison{
				Changed: []Rule{
					{Name: "a/one", Base: 1, Head: 2, New: []Located{{"in", at("a/one", 9, "one")}}},
					{Name: "a/two", Base: 2, Head: 1, Lost: []Located{{"in", two}}},
					{Name: "b/three", Head: 1, New: []Located{{"in", three}}},
				},
				Seen: map[string]int{"a/one": 2, "a/two": 1, "b/three": 1},
			},
		},
		{
			name: "another message on the same line",
			base: twice(run(one, at("a/one", 1, "other"))), head: twice(run(at("a/one", 1, "changed"), at("a/one", 1, "other"), at("a/one", 1, "zero"))),
			want: Comparison{
				Changed: []Rule{{
					Name: "a/one", Base: 2, Head: 3,
					New:      []Located{{"in", at("a/one", 1, "zero")}},
					Messages: []Message{{Located{"in", one}, "changed"}},
				}},
				Seen: map[string]int{"a/one": 3}, Unseen: []string{"a/two", "b/three"},
			},
		},
		{
			name: "differs within a build",
			base: []Run{run(one, two), run(one)}, head: twice(run(one)),
			want: Comparison{
				Unstable: []Located{{"in", two}},
				Seen:     map[string]int{"a/one": 1}, Unseen: []string{"a/two", "b/three"},
			},
		},
		{
			name: "a repeat differs within a build",
			base: twice(run(one, three)), head: twice(run(one, two, three)),
			repeats: []Repeat{{Base: twice(only(rules[:2], one)), Head: []Run{only(rules[:2], one, two), only(rules[:2], one)}}},
			want: Comparison{
				Unstable: []Located{{"in", two}},
				Seen:     map[string]int{"a/one": 1, "b/three": 1}, Unseen: []string{"a/two"},
			},
		},
		{
			name: "the other build finds it in the second repeat",
			base: twice(run(one)), head: twice(run(one, two)),
			repeats: []Repeat{
				{Base: twice(only(rules[1:2])), Head: twice(only(rules[1:2], two))},
				{Base: twice(only(rules[1:2], two)), Head: twice(only(rules[1:2]))},
			},
			want: Comparison{
				Unstable: []Located{{"in", two}},
				Seen:     map[string]int{"a/one": 1}, Unseen: []string{"a/two", "b/three"},
			},
		},
		{
			name: "the text depends on the rules that run",
			base: twice(run(one, two)), head: twice(run(one)),
			repeats: []Repeat{{Base: twice(only(rules[1:2], at("a/two", 2, "alone"))), Head: twice(only(rules[1:2]))}},
			want: Comparison{
				Changed: []Rule{{Name: "a/two", Base: 1, Lost: []Located{{"in", two}}}},
				Seen:    map[string]int{"a/one": 1, "a/two": 1}, Unseen: []string{"b/three"},
			},
		},
		{
			name: "the same text again, next to one that comes and goes",
			base: []Run{run(one, at("a/one", 1, "noise")), run(one)}, head: twice(run(at("a/one", 1, "other"))),
			repeats: []Repeat{{Base: twice(only(rules[:1], one, at("a/one", 1, "noise"))), Head: twice(only(rules[:1], at("a/one", 1, "other")))}},
			want: Comparison{
				Changed:  []Rule{{Name: "a/one", Base: 1, Head: 1, Messages: []Message{{Located{"in", one}, "other"}}}},
				Unstable: []Located{{"in", at("a/one", 1, "noise")}},
				Seen:     map[string]int{"a/one": 1}, Unseen: []string{"a/two", "b/three"},
			},
		},
		{
			name: "a repeat failed",
			base: twice(run(one)), head: twice(run(two)),
			repeats: []Repeat{{Base: []Run{run(one)}, Head: []Run{{Error: "killed"}}}},
			want:    Comparison{Failures: []Failure{{"in", "head", "killed"}}},
		},
		{
			name: "rules of one build",
			base: twice(only([]string{"a/one", "a/two"}, one, two)), head: twice(only([]string{"a/one", "b/three"}, one, three)),
			want: Comparison{Seen: map[string]int{"a/one": 1}, Added: []string{"b/three"}, Removed: []string{"a/two"}},
		},
		{
			name: "one run failed",
			base: twice(run(one)), head: []Run{run(one), {Error: "exit 2: panic"}},
			want: Comparison{Failures: []Failure{{"in", "head", "exit 2: panic"}}},
		},
		{
			name: "both builds failed",
			base: twice(Run{Error: "killed"}), head: twice(Run{}),
			want: Comparison{Failures: []Failure{{"in", "base", "killed"}, {"in", "head", "no output"}}},
		},
		{
			name: "one run each",
			base: []Run{run()}, head: nil,
			want: Comparison{Failures: []Failure{{"in", "base", "was not linted twice"}, {"in", "head", "was not linted twice"}}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.want.Inputs = []string{"in"}
			if got := Compare([]Input{{Name: "in", Base: tt.base, Head: tt.head, Repeats: tt.repeats}}); text(t, got) != text(t, tt.want) {
				t.Errorf("got\n%s\nwant\n%s", text(t, got), text(t, tt.want))
			}
		})
	}
}

// text makes empty and nil the same.
func text(t *testing.T, c Comparison) string {
	t.Helper()
	if c.Seen == nil {
		c.Seen = map[string]int{}
	}
	data, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSilent(t *testing.T) {
	one, other := at("a/one", 1, "one"), at("a/one", 2, "one")
	c := Compare([]Input{
		{Name: "first", Base: twice(run(one)), Head: twice(run())},
		{Name: "second", Base: twice(run(other)), Head: twice(run())},
	})
	if len(c.Changed) != 1 || !c.Changed[0].Silent() || c.Changed[0].Base != 2 {
		t.Errorf("a/one is not silent: %+v", c.Changed)
	}
	c = Compare([]Input{
		{Name: "first", Base: twice(run(one)), Head: twice(run())},
		{Name: "second", Base: twice(run(other)), Head: twice(run(other))},
	})
	if len(c.Changed) != 1 || c.Changed[0].Silent() {
		t.Errorf("a/one finds something in another input: %+v", c.Changed)
	}
}

func TestChanged(t *testing.T) {
	in := Input{Base: twice(run()), Head: twice(run(at("a/one", 1, ""), at("a/two", 1, ""), at("b/three", 1, "")))}
	if got, want := in.Changed(), []string{"a/one", "a/two", "b/three"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestCompareParts(t *testing.T) {
	part := func(rule string) Run { return Run{Output: &Output{Rules: []string{rule}}} }
	c := Compare([]Input{
		{Name: "in", Base: twice(part("a/one")), Head: []Run{{Error: "exit 2: panic"}}, Without: []string{"x: hangs"}},
		{Name: "in", Base: twice(part("b/two")), Head: twice(part("b/two")), Without: []string{"y: panics"}},
	})
	if len(c.Removed) > 0 {
		t.Errorf("the rules %v look removed, but a build failed", c.Removed)
	}
	if want := []string{"x: hangs", "y: panics"}; !slices.Equal(c.Without["in"], want) || len(c.Inputs) != 1 {
		t.Errorf("without %v in %v, want %v", c.Without["in"], c.Inputs, want)
	}
}
