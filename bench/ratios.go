package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// Ratio is golyze's time over another tool's on one repository and scenario,
// from samples interleaved in one run. Only the ratio is comparable between
// runs on different machines; the times are kept to read it by.
type Ratio struct {
	Repo     string `json:"repo"`
	Scenario string `json:"scenario"`
	Against  string `json:"against"`
	// CPU is the model of the machine that ran the pairs. The ratio depends
	// on it: between CI runners of different models it moved by 10 to 26%,
	// against 1 to 2% on the same model, so a series compares within one.
	CPU      string  `json:"cpu,omitempty"`
	Pairs    int     `json:"pairs"`
	Wall     float64 `json:"wall"` // median of the per-pair ratios
	WallLo   float64 `json:"wallLo"`
	WallHi   float64 `json:"wallHi"`
	CPUTime  float64 `json:"cpuTime"`
	GolyzeS  float64 `json:"golyzeSec"`
	AgainstS float64 `json:"againstSec"`
	// Issue counts seen across samples; more than one means a tool's output
	// changed between samples of the same input.
	GolyzeIssues  []int `json:"golyzeIssues"`
	AgainstIssues []int `json:"againstIssues"`
	Failed        int   `json:"failed"`
}

// ratios pairs each golyze sample with the other tools' samples of the same
// index, which ran next to it in the rotation, so a drift of the machine
// during the run moves both sides of a pair together.
func ratios(r io.Reader, against []string) ([]Ratio, error) {
	type key struct {
		Repo, Scenario string
		Index          int
	}
	byTool := map[string]map[key]Sample{}
	var order []key
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, err
		}
		if s.Procs != 0 {
			continue
		}
		k := key{s.Repo, s.Scenario, s.Index}
		if byTool[s.Tool] == nil {
			byTool[s.Tool] = map[key]Sample{}
		}
		byTool[s.Tool][k] = s
		if s.Tool == "golyze" {
			order = append(order, k)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	type cell struct{ Repo, Scenario, Against string }
	acc := map[cell]*Ratio{}
	walls := map[cell][2][]float64{}
	cpus := map[cell][]float64{}
	var cells []cell
	for _, k := range order {
		g := byTool["golyze"][k]
		for _, t := range against {
			o, ok := byTool[t][k]
			if !ok {
				continue
			}
			c := cell{k.Repo, k.Scenario, t}
			if acc[c] == nil {
				acc[c] = &Ratio{Repo: k.Repo, Scenario: k.Scenario, Against: t}
				cells = append(cells, c)
			}
			a := acc[c]
			if g.Error != "" || o.Error != "" {
				a.Failed++
				continue
			}
			a.Pairs++
			w := walls[c]
			w[0] = append(w[0], g.WallSec)
			w[1] = append(w[1], o.WallSec)
			walls[c] = w
			cpus[c] = append(cpus[c], (g.UserSec+g.SysSec)/(o.UserSec+o.SysSec))
			if !slices.Contains(a.GolyzeIssues, g.Issues) {
				a.GolyzeIssues = append(a.GolyzeIssues, g.Issues)
			}
			if !slices.Contains(a.AgainstIssues, o.Issues) {
				a.AgainstIssues = append(a.AgainstIssues, o.Issues)
			}
		}
	}
	out := make([]Ratio, 0, len(cells))
	for _, c := range cells {
		a := acc[c]
		w := walls[c]
		per := make([]float64, len(w[0]))
		for i := range per {
			per[i] = w[0][i] / w[1][i]
		}
		a.Wall = median(per)
		a.WallLo, a.WallHi = medianCI(per)
		a.CPUTime = median(cpus[c])
		a.GolyzeS, a.AgainstS = median(w[0]), median(w[1])
		out = append(out, *a)
	}
	return out, nil
}

func writeRatios(w io.Writer, rs []Ratio) {
	fmt.Fprintln(w, "Ratio: median of golyze / tool over samples that ran next to each other, with a 95% bootstrap interval; below 1 means golyze is faster.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "| Repo | Scenario | Tool | golyze | Tool time | Ratio (95% interval) | CPU time ratio | Issues golyze / tool | Failed | Machine |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|---|---|---|")
	for _, r := range rs {
		fmt.Fprintf(w, "| %s | %s | %s | %s | %s | %.3f (%.3f–%.3f) | %.3f | %s / %s | %d | %s |\n",
			r.Repo, r.Scenario, r.Against, secs(r.GolyzeS), secs(r.AgainstS), r.Wall, r.WallLo, r.WallHi, r.CPUTime,
			ints2s(r.GolyzeIssues), ints2s(r.AgainstIssues), r.Failed, r.CPU)
	}
}

func ints2s(xs []int) string {
	s := ""
	for i, x := range xs {
		if i > 0 {
			s += ","
		}
		s += fmt.Sprint(x)
	}
	if s == "" {
		return "–"
	}
	return s
}

// ratiosCmd prints the ratios of a run and keeps them as ratios.json in it.
// The machine comes from meta-<repo>.json, where the Bench tools workflow
// keeps each job's meta.json, or else from the run's own meta.json.
func ratiosCmd(dir string, out io.Writer) error {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	rs, err := ratios(f, []string{"guff", "golangci-lint"})
	if err != nil {
		return err
	}
	for i := range rs {
		for _, name := range []string{"meta-" + rs[i].Repo + ".json", "meta.json"} {
			var m struct{ Host map[string]string }
			if readJSON(filepath.Join(dir, name), &m) == nil {
				rs[i].CPU = m.Host["cpu"]
				break
			}
		}
	}
	writeRatios(out, rs)
	return writeJSON(filepath.Join(dir, "ratios.json"), rs)
}
