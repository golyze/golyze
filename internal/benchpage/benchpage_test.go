package benchpage

import (
	"slices"
	"strings"
	"testing"
)

func testData(repos ...string) *Data {
	d := &Data{Golyze: "v0.1.0", Go: "1.27.5", Staticcheck: "v0.8.2"}
	for _, name := range repos {
		r := Repo{Name: name, Run: "https://example.com/" + name, Date: "2026-12-29", Seconds: map[string]map[string][]float64{}}
		for _, c := range Columns() {
			if r.Seconds[c.Tool] == nil {
				r.Seconds[c.Tool] = map[string][]float64{}
			}
			time := 0.1
			if c.Tool != golyze {
				time = 0.25
			}
			r.Seconds[c.Tool][c.Scenario] = slices.Repeat([]float64{time}, samplesOf(name, c.Scenario))
		}
		d.Repos = append(d.Repos, r)
	}
	return d
}

func TestPage(t *testing.T) {
	d := testData("tailscale", "zap")
	d.Repos[1].Seconds[golyze]["edit-api"] = slices.Repeat([]float64{0.5}, 20)
	page, err := d.Page()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Measured on 2026-12-29 ([run 1](https://example.com/tailscale) and [run 2](https://example.com/zap)).",
		"| tailscale | 0.10 | 0.10 | 0.25 (2.5×) | 0.25 (2.5×) |",
		"| zap | 0.50 | 0.10 | 0.25 (0.5×) | 0.25 (0.5×) |",
		"these miss it after a new exported function: zap (0.50).",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q in:\n%s", want, page)
		}
	}
	if got := d.SlowestEdit(); got != 0.5 {
		t.Errorf("SlowestEdit() = %v", got)
	}
}

func TestPageRefusesOtherSampleCounts(t *testing.T) {
	for _, n := range []int{19, 40} {
		d := testData("zap")
		d.Repos[0].Seconds["go-vet"]["edit-api"] = slices.Repeat([]float64{1}, n)
		if _, err := d.Page(); err == nil || !strings.Contains(err.Error(), "times of go-vet for edit-api") {
			t.Errorf("%d samples: %v", n, err)
		}
	}
}
