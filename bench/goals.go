package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
)

// goal is one condition of the Goals table in docs/design.md: golyze's median
// wall time on a scenario against a fixed bound or another tool's median.
type goal struct {
	name     string
	scenario string
	// against names the tool golyze is compared with; empty compares with
	// bound in seconds.
	against string
	factor  float64 // golyze must be at most against's median / factor
	bound   float64
}

var goals = []goal{
	{name: "CI cold (≥10x golangci-lint)", scenario: "ci-cold", against: "golangci-lint", factor: 10},
	{name: "Dev cold (≤ guff)", scenario: "dev-cold", against: "guff", factor: 1},
	{name: "No change (≤0.1s)", scenario: "warm", bound: 0.1},
	{name: "Edit, append (≤0.3s)", scenario: "edit-append", bound: 0.3},
	{name: "Edit, shift (≤0.3s)", scenario: "edit-shift", bound: 0.3},
}

// medians reads every samples.jsonl under dirs and returns the median
// wall time per repository, scenario and tool, all cores only.
func medians(dirs []string) (map[cellKey]float64, []string, error) {
	walls := map[cellKey][]float64{}
	var repos []string
	for _, dir := range dirs {
		f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
		if err != nil {
			return nil, nil, err
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			var s Sample
			if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
				_ = f.Close()
				return nil, nil, err
			}
			if s.Procs != 0 || s.Error != "" {
				continue
			}
			k := cellKey{s.Repo, s.Scenario, s.Tool, 0}
			walls[k] = append(walls[k], s.WallSec)
			if !slices.Contains(repos, s.Repo) {
				repos = append(repos, s.Repo)
			}
		}
		_ = f.Close()
		if err := sc.Err(); err != nil {
			return nil, nil, err
		}
	}
	out := map[cellKey]float64{}
	for k, w := range walls {
		out[k] = median(w)
	}
	return out, repos, nil
}

// goalsTable prints golyze's status against each goal, per repository of the
// golyze run, with the geometric mean of the ratio to the target.
func goalsTable(golyzeRun string, baselines []string, out io.Writer) error {
	m, repos, err := medians(append([]string{golyzeRun}, baselines...))
	if err != nil {
		return err
	}
	var golyzeRepos []string
	for _, r := range repos {
		for _, g := range goals {
			if _, ok := m[cellKey{r, g.scenario, "golyze", 0}]; ok && !slices.Contains(golyzeRepos, r) {
				golyzeRepos = append(golyzeRepos, r)
			}
		}
	}
	fmt.Fprintln(out, "Each cell: golyze median / target (ratio, ✓ when ≤ 1).")
	fmt.Fprintln(out)
	fmt.Fprint(out, "| Repo |")
	for _, g := range goals {
		fmt.Fprintf(out, " %s |", g.name)
	}
	fmt.Fprint(out, "\n|---|")
	for range goals {
		fmt.Fprint(out, "---|")
	}
	fmt.Fprintln(out)
	logSum := make([]float64, len(goals))
	count := make([]int, len(goals))
	pass := make([]int, len(goals))
	for _, r := range golyzeRepos {
		fmt.Fprintf(out, "| %s |", r)
		for i, g := range goals {
			v, ok := m[cellKey{r, g.scenario, "golyze", 0}]
			target := g.bound
			if g.against != "" {
				base, bok := m[cellKey{r, g.scenario, g.against, 0}]
				if !bok {
					ok = false
				}
				target = base / g.factor
			}
			if !ok {
				fmt.Fprint(out, " – |")
				continue
			}
			ratio := v / target
			mark := "✗"
			if ratio <= 1 {
				mark = "✓"
				pass[i]++
			}
			logSum[i] += math.Log(ratio)
			count[i]++
			fmt.Fprintf(out, " %s / %s (%.2f %s) |", dur(v), dur(target), ratio, mark)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprint(out, "| **pass, geomean ratio** |")
	for i := range goals {
		if count[i] == 0 {
			fmt.Fprint(out, " – |")
			continue
		}
		fmt.Fprintf(out, " %d/%d, %.2f |", pass[i], count[i], math.Exp(logSum[i]/float64(count[i])))
	}
	fmt.Fprintln(out)
	return nil
}

func dur(sec float64) string {
	if sec < 1 {
		return fmt.Sprintf("%.0fms", sec*1000)
	}
	return fmt.Sprintf("%.2fs", sec)
}
