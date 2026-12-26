package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
)

// latencyBounds are the Goals bounds on golyze's own time, in seconds.
// edit-api has none: the Goals' one-file change is the comment, and an API
// change is reported beside it to show how far an edit spreads.
var latencyBounds = map[string]float64{
	scenarioWarm:       0.1,
	scenarioEditAppend: 0.3,
	scenarioEditShift:  0.3,

	publishedPrefix + scenarioWarm:       0.1,
	publishedPrefix + scenarioEditAppend: 0.3,
	publishedPrefix + scenarioEditShift:  0.3,
	publishedPrefix + scenarioEditAPI:    0.3,
}

var latencyScenarios = []string{scenarioWarm, scenarioEditAppend, scenarioEditShift, scenarioEditAPI,
	publishedPrefix + scenarioWarm, publishedPrefix + scenarioEditAppend, publishedPrefix + scenarioEditShift, publishedPrefix + scenarioEditAPI}

// percentile is the nearest-rank percentile p (0 to 100) of xs.
func percentile(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := slices.Sorted(slices.Values(xs))
	i := int(math.Ceil(p/100*float64(len(s)))) - 1
	return s[max(i, 0)]
}

type latencyCell struct {
	Repo, Scenario, CPU string
	Procs               int // 0 for all cores
	N                   int
	P50, P95, Max       float64
	Errors              int
}

// latencyCells reads golyze's samples of the latency scenarios, per core
// limit, and the CPU model of each repository's runner from the run's meta files.
func latencyCells(dir string) ([]latencyCell, error) {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	type key struct {
		repo, scenario string
		procs          int
	}
	walls := map[key][]float64{}
	errs := map[key]int{}
	var keys []key
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, err
		}
		if s.Tool != "golyze" || !slices.Contains(latencyScenarios, s.Scenario) {
			continue
		}
		k := key{s.Repo, s.Scenario, s.Procs}
		if _, ok := walls[k]; !ok && errs[k] == 0 {
			keys = append(keys, k)
		}
		if s.Error != "" {
			errs[k]++
			continue
		}
		walls[k] = append(walls[k], s.WallSec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	var out []latencyCell
	for _, k := range keys {
		c := latencyCell{Repo: k.repo, Scenario: k.scenario, Procs: k.procs, N: len(walls[k]), Errors: errs[k],
			P50: percentile(walls[k], 50), P95: percentile(walls[k], 95), Max: percentile(walls[k], 100)}
		c.CPU = machine(dir, k.repo)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b latencyCell) int {
		return cmp.Or(cmp.Compare(a.Repo, b.Repo), cmp.Compare(a.Procs, b.Procs),
			cmp.Compare(slices.Index(latencyScenarios, a.Scenario), slices.Index(latencyScenarios, b.Scenario)))
	})
	return out, nil
}

// latencyCmd prints golyze's p50, p95 and maximum wall time per repository
// and scenario, the p95 judged against the Goals bound, and per CPU model
// the worst p95 over its bound.
func latencyCmd(dir string, out io.Writer) error {
	cells, err := latencyCells(dir)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "golyze's wall time: p50 / p95 / max over the samples; ✓ when the p95 is within the Goals bound.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| Repo | Scenario | n | p50 | p95 | max | Bound | Machine |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|")
	type agg struct {
		pass, n int
		worst   float64
	}
	byModel := map[[2]string]*agg{}
	for _, c := range cells {
		bound, ok := latencyBounds[c.Scenario]
		mark := "–"
		if ok {
			k := [2]string{c.CPU, c.Scenario}
			a := byModel[k]
			if a == nil {
				a = &agg{}
				byModel[k] = a
			}
			a.n++
			a.worst = max(a.worst, c.P95/bound)
			mark = fmt.Sprintf("%s ✗", dur(bound))
			if c.P95 <= bound && c.Errors == 0 && c.N > 0 {
				mark = fmt.Sprintf("%s ✓", dur(bound))
				a.pass++
			}
		}
		n := fmt.Sprint(c.N)
		if c.Errors > 0 {
			n += fmt.Sprintf(" (%d failed)", c.Errors)
		}
		scenario := c.Scenario
		if c.Procs != 0 {
			scenario += fmt.Sprintf(" (%d cores)", c.Procs)
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s | %s | %s | %s | %s |\n", c.Repo, scenario, n, dur(c.P50), dur(c.P95), dur(c.Max), mark, c.CPU)
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| Machine | Scenario | Pass | Worst p95 / bound |")
	fmt.Fprintln(out, "|---|---|---|---|")
	keys := slices.SortedFunc(func(yield func([2]string) bool) {
		for k := range byModel {
			if !yield(k) {
				return
			}
		}
	}, func(a, b [2]string) int {
		return cmp.Or(cmp.Compare(a[0], b[0]), cmp.Compare(slices.Index(latencyScenarios, a[1]), slices.Index(latencyScenarios, b[1])))
	})
	for _, k := range keys {
		a := byModel[k]
		fmt.Fprintf(out, "| %s | %s | %d/%d | %.2f |\n", k[0], k[1], a.pass, a.n, a.worst)
	}
	return nil
}

func dur(sec float64) string {
	if sec < 1 {
		return fmt.Sprintf("%.0fms", sec*1000)
	}
	return fmt.Sprintf("%.2fs", sec)
}
