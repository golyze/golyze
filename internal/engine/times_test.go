package engine

import (
	"bytes"
	"reflect"
	"runtime/pprof"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/config"
)

// timesOf lints a package with the rules, and returns what they cost.
func timesOf(t *testing.T, files map[string]string) *TimeTable {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.com/m\n\ngo 1.27\n"
	writeTree(t, dir, files)
	var profile bytes.Buffer
	if err := pprof.StartCPUProfile(&profile); err != nil {
		t.Skip(err)
	}
	res, err := Run(Options{Dir: dir, Configs: config.Nearest(Presets), Timing: true})
	pprof.StopCPUProfile()
	if err != nil {
		t.Fatal(err)
	}
	table, err := res.Times.Table(profile.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return table
}

// sharedByRules sums what is no rule's own and yet needed by some.
func sharedByRules(table *TimeTable) (cpu time.Duration) {
	for _, c := range table.Shared {
		if len(c.Rules) > 0 {
			cpu += c.CPU
		}
	}
	return cpu
}

// TestSaved checks that the run which the rules of a linter share is saved
// with the linter, and with a rule only where no other one needs it.
func TestSaved(t *testing.T) {
	const two = "rules:\n  staticcheck/SA4012: error\n  staticcheck/SA4005: error\n"
	const one = "rules:\n  staticcheck/SA4005: error\n"
	const shared = "buildir"
	const src = "\n\nvar X int = 1\n"
	table := timesOf(t, map[string]string{".golyze.yaml": two, "a.go": "package m" + src})
	both, rule, linter := table.Shared[shared], table.Rules["staticcheck/SA4005"], table.Linters["staticcheck"]
	if want := []string{"staticcheck/SA4005", "staticcheck/SA4012"}; both.CPU == 0 || !slices.Equal(both.Rules, want) {
		t.Errorf("shared: %+v, want some CPU time and the rules %q", both, want)
	}
	if rule.Saved != rule.CPU {
		t.Errorf("rule: %+v, want nothing saved but its own", rule)
	}
	if linter.Saved != linter.CPU+sharedByRules(table) {
		t.Errorf("linter: %+v, want what the rules share, %v, saved too", linter, sharedByRules(table))
	}

	// Where SA4005 is the only rule, the run is for it alone.
	table = timesOf(t, map[string]string{".golyze.yaml": two, "a.go": "package m" + src, "sub/.golyze.yaml": one, "sub/a.go": "package sub" + src})
	rule, linter = table.Rules["staticcheck/SA4005"], table.Linters["staticcheck"]
	// SA4005 needs more than what it has in common with the other rule.
	if alone, all := rule.Saved-rule.CPU, sharedByRules(table); alone <= 0 || alone >= all {
		t.Errorf("rule: %+v, want a part of the shared %v saved too", rule, all)
	}
	if linter.Saved != linter.CPU+sharedByRules(table) {
		t.Errorf("linter: %+v, want what the rules share, %v, saved too", linter, sharedByRules(table))
	}
}

// TestTimesOfOthers checks that what the other golyzes of a run send is added.
func TestTimesOfOthers(t *testing.T) {
	var profile bytes.Buffer
	if err := pprof.StartCPUProfile(&profile); err != nil {
		t.Skip(err)
	}
	pprof.StopCPUProfile()
	other := func(name, rule string) *TimeTable {
		return &TimeTable{
			Timed: []string{name}, Rules: map[string]Cost{rule: {1, 2, 3}, "x/same": {10, 20, 30}},
			Linters: map[string]Cost{"x": {11, 22, 33}}, Shared: map[string]SharedCost{"base": {5, 6, []string{rule, "x/same"}}},
		}
	}
	times := &Times{others: []*TimeTable{other("b", "x/b"), other("a", "x/a")}}
	got, err := times.Table(profile.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	want := &TimeTable{
		Timed: []string{"a", "b"}, Rules: map[string]Cost{"x/a": {1, 2, 3}, "x/b": {1, 2, 3}, "x/same": {20, 40, 60}},
		Linters: map[string]Cost{"x": {22, 44, 66}}, Shared: map[string]SharedCost{"base": {10, 12, []string{"x/a", "x/b", "x/same"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// TestWriteTimes checks what is said where there is little to show.
func TestWriteTimes(t *testing.T) {
	var profile bytes.Buffer
	if err := pprof.StartCPUProfile(&profile); err != nil {
		t.Skip(err)
	}
	pprof.StopCPUProfile()
	rules := map[string]Cost{"x/a": {1, 2, 3}}
	for _, c := range []struct {
		name  string
		times *Times
		want  string
	}{
		{"nothing changed", nil, "\nno times: this run analyzed no package."},
		{"only dependencies", &Times{all: map[string]bool{"a": true}, others: []*TimeTable{{Rules: rules}}}, "\ntimes for 0 of 1 packages; "},
		{"no rules", &Times{all: map[string]bool{"a": true}, timed: map[string]bool{"a": true}}, "\nno times: no rule is on"},
	} {
		var b strings.Builder
		if err := c.times.Write(&b, profile.Bytes(), false); err != nil || !strings.HasPrefix(b.String(), c.want) {
			t.Errorf("%s: %v, %q, want it to start with %q", c.name, err, b.String(), c.want)
		}
	}
}

func TestCostliest(t *testing.T) {
	var rows []timeRow
	for i := range 20 {
		rows = append(rows, timeRow{name: string(rune('a' + i)), cpu: time.Duration(100-i) * time.Millisecond, elapsed: time.Duration(100-i) * time.Millisecond})
	}
	rows[19].cpu, rows[19].elapsed = 0, time.Second
	top, rest := costliest(rows)
	var names strings.Builder
	for _, r := range top {
		names.WriteString(r.name)
	}
	if got := names.String(); got != "abcdefghti" || len(rest) != 10 {
		t.Errorf("got %s and %d more, want the most CPU time, then what waits", got, len(rest))
	}
}
