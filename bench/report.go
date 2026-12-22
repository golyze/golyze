package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type cellKey struct {
	Repo, Scenario, Tool string
	Procs                int
}

// report prints one Markdown table per scenario and core count from a run's
// samples. A failed sample is listed, never averaged in.
func report(dir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	cells := map[cellKey][]Sample{}
	var order []cellKey
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		k := cellKey{s.Repo, s.Scenario, s.Tool, s.Procs}
		if _, ok := cells[k]; !ok {
			order = append(order, k)
		}
		cells[k] = append(cells[k], s)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	type group struct {
		Scenario string
		Procs    int
	}
	var groups []group
	for _, k := range order {
		g := group{k.Scenario, k.Procs}
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	for _, g := range groups {
		procs := "all cores"
		if g.Procs > 0 {
			procs = fmt.Sprintf("%d cores", g.Procs)
		}
		fmt.Fprintf(out, "\n### %s, %s\n\n", g.Scenario, procs)
		fmt.Fprintln(out, "| Repo | Tool | Wall median (95% CI) | Noise | CPU (user+sys) | Peak RSS | Issues | Failed |")
		fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|")
		for _, k := range order {
			if k.Scenario != g.Scenario || k.Procs != g.Procs {
				continue
			}
			var wall, cpu, rss []float64
			issues := map[int]bool{}
			var failed []string
			for _, s := range cells[k] {
				if s.Error != "" {
					failed = append(failed, s.Error)
					continue
				}
				wall = append(wall, s.WallSec)
				cpu = append(cpu, s.UserSec+s.SysSec)
				rss = append(rss, s.MaxRSSMB)
				issues[s.Issues] = true
			}
			lo, hi := medianCI(wall)
			fmt.Fprintf(out, "| %s | %s | %s (%s–%s) | %s | %s | %.0f MB | %s | %d |\n",
				k.Repo, k.Tool, secs(median(wall)), secs(lo), secs(hi), pct(halfSplitNoise(wall)),
				secs(median(cpu)), median(rss), issueSet(issues), len(failed))
		}
	}
	return nil
}

func secs(s float64) string {
	switch {
	case s != s:
		return "–"
	case s < 1:
		return fmt.Sprintf("%.0fms", s*1000)
	default:
		return fmt.Sprintf("%.2fs", s)
	}
}

func pct(f float64) string {
	if f != f {
		return "–"
	}
	return fmt.Sprintf("%.1f%%", f*100)
}

// issueSet shows the issue counts seen; more than one value means the tool's
// output was not stable across samples.
func issueSet(m map[int]bool) string {
	var xs []string
	for n := range m {
		xs = append(xs, fmt.Sprint(n))
	}
	slices.Sort(xs)
	return strings.Join(xs, "/")
}
