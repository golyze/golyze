package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// steady returns n samples of a row in which golyze takes pct percent longer.
func steady(n int, pct float64) rowTimes {
	var r rowTimes
	r.head, r.base = slices.Repeat([]float64{1 + pct/100}, n), slices.Repeat([]float64{1}, n)
	r.headCPU, r.baseCPU = r.head, r.base
	return r
}

func TestJudgeRow(t *testing.T) {
	join := func(a, b rowTimes) rowTimes {
		return rowTimes{head: append(slices.Clone(a.head), b.head...), base: append(slices.Clone(a.base), b.base...)}
	}
	for _, tc := range []struct {
		name     string
		scenario string
		atLeast  float64
		row      rowTimes
		want     rowState
	}{
		{"no slower", scenarioWarm, 0, steady(4, 0.9), rowPassed},
		{"faster", scenarioWarm, 0, steady(4, -20), rowPassed},
		{"too few samples to tell", scenarioWarm, 0, steady(4, 50), rowOpen},
		{"slower at first only", scenarioWarm, 0, join(steady(4, 10), steady(12, 0)), rowPassed},
		{"a little slower", scenarioWarm, 0, steady(16, 1.9), rowPassed},
		{"slower, not to the end yet", scenarioWarm, 0, steady(64, 3), rowOpen},
		{"slower to the end", scenarioWarm, 0, steady(128, 2.1), rowSlower},
		{"a cold row ends earlier", publishedPrefix + scenarioDevCold, 0, steady(64, 2.1), rowSlower},
		{"much slower", scenarioWarm, 0, steady(32, 13), rowSlower},
		{"slower by too little to count", scenarioWarm, 10, steady(16, 9), rowPassed},
		{"samples past the look that decided", scenarioWarm, 0, join(steady(4, 0), steady(124, 30)), rowPassed},
	} {
		if got, pct := tc.row.judge(tc.scenario, tc.atLeast); got != tc.want {
			t.Errorf("%s: state %d at %+.1f%%, want %d", tc.name, got, pct, tc.want)
		}
	}
}

func TestLooks(t *testing.T) {
	last := looks[len(looks)-1]
	if last.openRows != 0 || !slices.ContainsFunc(looks, func(l look) bool { return l.samples == coldSamples }) || !slices.ContainsFunc(looks, func(l look) bool { return l.samples == clearSamples }) {
		t.Error("no look decides on every row, or on the cold ones, or on those that are clearly slower")
	}
	for i, l := range looks[1:] {
		// An odd number of new samples would let one build go second more often.
		if prev := looks[i]; l.samples <= prev.samples || (l.samples-prev.samples)%2 != 0 || l.slowerPct < prev.slowerPct {
			t.Errorf("look %+v does not go on from %+v", l, prev)
		}
	}
}

func writeSamples(t *testing.T, samples []Sample) string {
	t.Helper()
	var b strings.Builder
	for _, s := range samples {
		line, _ := json.Marshal(s)
		b.Write(append(line, '\n'))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "samples.jsonl"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestJudgeRun(t *testing.T) {
	samples := func(scenario string, n int, wall, cpu float64) (out []Sample) {
		for range n {
			out = append(out,
				Sample{Repo: "lo", Tool: "golyze", Scenario: scenario, WallSec: wall, UserSec: cpu},
				Sample{Repo: "lo", Tool: "golyze-base", Scenario: scenario, WallSec: 1, UserSec: 1})
		}
		return out
	}
	for _, tc := range []struct {
		name    string
		samples []Sample
		slower  bool
		want    string
	}{
		{"nothing slower", append(samples("warm", 4, 1, 1), samples("edit-api", 4, 0.8, 1)...), false, "None of the 2 rows got slower."},
		{"only CPU time", samples("warm", 4, 1, 1.5), false, "- geomean CPU time: +50.00%"},
		{"one row slower", append(samples("warm", 4, 1, 1), samples("edit-api", 128, 1.03, 1)...), true, "| lo | edit-api | 1000ms | 1030ms | +3.0% **slower** | 128 |"},
		{"stopped with an open row", samples("warm", 16, 1.03, 1), true, "| lo | warm | 1000ms | 1030ms | +3.0% slower so far | 16 |"},
	} {
		var out strings.Builder
		slower, err := judgeRun(writeSamples(t, tc.samples), &out)
		if err != nil || slower != tc.slower || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s: slower %v, error %v, want %v with %q in\n%s", tc.name, slower, err, tc.slower, tc.want, out.String())
		}
	}
	if _, err := judgeRun(writeSamples(t, nil), &strings.Builder{}); err == nil {
		t.Error("a run without samples has a verdict")
	}
	if _, err := judgeRun(writeSamples(t, samples("warm", 1, 1, 1)[:1]), &strings.Builder{}); err == nil {
		t.Error("a row of one build has a verdict")
	}
}
