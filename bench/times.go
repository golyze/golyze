package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// timesColumn is a column of the tables that timesCmd prints: a tool, and
// whether golyze has the published analyzers as well.
type timesColumn struct {
	title, tool string
	published   bool
}

var timesColumns = []timesColumn{
	{"golyze", "golyze", false},
	{"go vet", goVetTool, false},
	{"staticcheck", staticcheckTool, false},
	{"golyze with published analyzers", "golyze", true},
}

// timesCmd prints, for each scenario of a run, how long each tool took in each
// repository: the median wall time over the samples, on all cores. The
// machine comes from meta-<repo>.json, where the Bench tools workflow keeps each
// job's meta.json, or else from the run's own meta.json.
func timesCmd(dir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	type cell struct{ scenario, repo, title string }
	walls, failed := map[cell][]float64{}, map[cell]int{}
	repos := map[string][]string{} // by scenario
	var scenarios []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		scenario, published := strings.CutPrefix(s.Scenario, publishedPrefix)
		i := slices.IndexFunc(timesColumns, func(c timesColumn) bool { return c.tool == s.Tool && c.published == published })
		if s.Procs != 0 || i < 0 {
			continue
		}
		if !slices.Contains(scenarios, scenario) {
			scenarios = append(scenarios, scenario)
		}
		if !slices.Contains(repos[scenario], s.Repo) {
			repos[scenario] = append(repos[scenario], s.Repo)
		}
		c := cell{scenario, s.Repo, timesColumns[i].title}
		if s.Error != "" {
			failed[c]++
		} else {
			walls[c] = append(walls[c], s.WallSec)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	order := []string{scenarioDevCold, scenarioWarm, scenarioEditAppend, scenarioEditShift, scenarioEditAPI}
	slices.SortStableFunc(scenarios, func(a, b string) int { return cmp.Compare(slices.Index(order, a), slices.Index(order, b)) })
	for _, scenario := range scenarios {
		fmt.Fprintf(out, "#### %s\n\n| Repo |", scenario)
		for _, c := range timesColumns {
			fmt.Fprintf(out, " %s |", c.title)
		}
		fmt.Fprintf(out, " Machine |\n|---|%s\n", strings.Repeat("---|", len(timesColumns)+1))
		medians := make([][]float64, len(timesColumns))
		for _, r := range slices.Sorted(slices.Values(repos[scenario])) {
			fmt.Fprintf(out, "| %s |", r)
			for i, col := range timesColumns {
				c := cell{scenario, r, col.title}
				text := "–"
				if len(walls[c]) > 0 {
					m := median(walls[c])
					medians[i] = append(medians[i], m)
					text = dur(m)
				}
				if failed[c] > 0 {
					text += fmt.Sprintf(" (%d failed)", failed[c])
				}
				fmt.Fprintf(out, " %s |", text)
			}
			fmt.Fprintf(out, " %s |\n", machine(dir, r))
		}
		fmt.Fprint(out, "| **median** |")
		for _, m := range medians {
			if len(m) == 0 {
				fmt.Fprint(out, " – |")
			} else {
				fmt.Fprintf(out, " %s |", dur(median(m)))
			}
		}
		fmt.Fprint(out, " |\n\n")
	}
	return nil
}

// machine returns the CPU model on which a repository of a run was measured.
func machine(dir, repo string) string {
	for _, name := range []string{"meta-" + repo + ".json", "meta.json"} {
		var m struct{ Host map[string]string }
		if readJSON(filepath.Join(dir, name), &m) == nil {
			return m.Host["cpu"]
		}
	}
	return ""
}
