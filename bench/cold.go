package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// coldRatioTarget is how many times as long as without them a cold run on a
// developer machine may take with the published analyzers (docs/design.md,
// "Goals").
const coldRatioTarget = 1.5

// coldCmd prints golyze's time and peak memory on dev-cold in each repository
// of a run, without and with the published analyzers, and whether their ratio
// is within coldRatioTarget. It prints nothing when no repository has both.
func coldCmd(dir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	type cell struct{ wall, rss []float64 }
	plain, published := map[string]*cell{}, map[string]*cell{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		cells := plain
		switch s.Scenario {
		case scenarioDevCold:
		case publishedPrefix + scenarioDevCold:
			cells = published
		default:
			continue
		}
		if s.Tool != "golyze" || s.Procs != 0 || s.Error != "" {
			continue
		}
		if cells[s.Repo] == nil {
			cells[s.Repo] = &cell{}
		}
		cells[s.Repo].wall = append(cells[s.Repo].wall, s.WallSec)
		cells[s.Repo].rss = append(cells[s.Repo].rss, s.MaxRSSMB)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	repos := slices.DeleteFunc(slices.Sorted(maps.Keys(published)), func(r string) bool { return plain[r] == nil })
	if len(repos) == 0 {
		return nil
	}
	fmt.Fprintf(out, "### Cold runs with published analyzers\n\nThe target is at most %g times the time without them. Medians, without → with them.\n\n", coldRatioTarget)
	fmt.Fprintln(out, "| Repo | Wall | Ratio | Peak memory |\n|---|---|---|---|")
	met := 0
	for _, r := range repos {
		a, b := plain[r], published[r]
		ratio, mark := median(b.wall)/median(a.wall), "✗"
		if ratio <= coldRatioTarget {
			mark = "✓"
			met++
		}
		fmt.Fprintf(out, "| %s | %s → %s | %.2f %s | %.0f → %.0f MB |\n", r, secs(median(a.wall)), secs(median(b.wall)), ratio, mark, median(a.rss), median(b.rss))
	}
	fmt.Fprintf(out, "\nWithin the target: %d of %d.\n", met, len(repos))
	return nil
}
