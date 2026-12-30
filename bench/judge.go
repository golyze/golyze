package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// look is a point at which gate judges the rows that are still open, a row
// being a scenario on a repository.
type look struct {
	samples   int     // of either build, counted from the first one
	slowerPct float64 // a row stays open while golyze is at least this much slower
	// openRows is the number of open rows that fails the run at once, whichever
	// they are. Noise has never left as many open among the 81 rows of a pull
	// request. It bounds the time that a run with a real slowdown takes.
	openRows int
}

// looks double the samples each time, so that a row without a slowdown, which
// most are, costs few of them, and one that looks slower gets enough to tell.
// The figures come from replaying past runs (see bench/README.md, "CI").
var looks = []look{{4, 1, 60}, {8, 1.5, 32}, {16, 2, 16}, {32, 2, 6}, {64, 2, 4}, {128, 2, 0}}

const (
	// coldSamples are enough for a cold row: it takes up to ten times as long
	// as the others, and has half their noise.
	coldSamples = 64
	// A row that is clearPct slower after clearSamples needs no more of them.
	clearSamples = 32
	clearPct     = 12
)

type rowKey struct{ Repo, Scenario string }

type rowState int

const (
	rowOpen   rowState = iota // looks slower, and has samples to take
	rowPassed                 // not slower
	rowSlower                 // slower in every look
)

// rowTimes are the wall and CPU times of golyze (head) and golyze-base.
type rowTimes struct {
	head, base       []float64
	headCPU, baseCPU []float64
}

// judge replays the looks on the samples of a row. The change is the one at
// the look that decided, or at the last one with enough samples. One under
// atLeast percent does not count.
func (r rowTimes) judge(scenario string, atLeast float64) (state rowState, pct float64) {
	last := looks[len(looks)-1].samples
	if strings.HasSuffix(scenario, "cold") {
		last = coldSamples
	}
	n := min(len(r.head), len(r.base))
	for _, l := range looks {
		if n < l.samples {
			break
		}
		pct = changePct(r.head[:l.samples], r.base[:l.samples])
		switch {
		case pct < max(l.slowerPct, atLeast):
			return rowPassed, pct
		case l.samples >= last, l.samples >= clearSamples && pct >= clearPct:
			return rowSlower, pct
		}
	}
	return rowOpen, pct
}

func changePct(head, base []float64) float64 {
	return (median(head)/median(base) - 1) * 100
}

// readRows returns the times of golyze and golyze-base in a run by row, and
// the rows in the order in which they were first measured.
func readRows(dir string) (rows map[rowKey]*rowTimes, order []rowKey, err error) {
	f, err := os.Open(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	rows = map[rowKey]*rowTimes{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, nil, err
		}
		if s.Error != "" || s.Procs != 0 {
			continue
		}
		k := rowKey{s.Repo, s.Scenario}
		if rows[k] == nil {
			rows[k] = &rowTimes{}
			order = append(order, k)
		}
		rows[k].add(s)
	}
	return rows, order, sc.Err()
}

func (r *rowTimes) add(s Sample) {
	switch s.Tool {
	case "golyze":
		r.head, r.headCPU = append(r.head, s.WallSec), append(r.headCPU, s.UserSec+s.SysSec)
	case "golyze-base":
		r.base, r.baseCPU = append(r.base, s.WallSec), append(r.baseCPU, s.UserSec+s.SysSec)
	}
}

// judgeRun prints the verdict on the run in dir as Markdown and reports whether
// golyze got slower in wall time. A row that is still open counts as slower:
// gate leaves one only when it stopped because the run had failed.
func judgeRun(dir string, w io.Writer) (slower bool, err error) {
	rows, order, err := readRows(dir)
	if err != nil {
		return false, err
	}
	if len(order) == 0 {
		return false, fmt.Errorf("%s: no successful samples", dir)
	}
	var wall, cpu float64
	open := false
	var failed, passed strings.Builder
	for _, k := range order {
		r := rows[k]
		if len(r.head) == 0 || len(r.base) == 0 {
			return false, fmt.Errorf("%s %s has samples of only one build", k.Repo, k.Scenario)
		}
		wall += math.Log(median(r.head) / median(r.base))
		cpu += math.Log(median(r.headCPU) / median(r.baseCPU))
		state, pct := r.judge(k.Scenario, 0)
		b, mark := &passed, ""
		if state != rowPassed {
			slower = true
			b, mark = &failed, " **slower**"
			if state == rowOpen {
				open, mark = true, " slower so far"
			}
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %+.1f%%%s | %d |\n", k.Repo, k.Scenario, ms(median(r.base)), ms(median(r.head)), pct, mark, len(r.head))
	}
	const header = "| Repo | Scenario | Base | Head | Change | Samples |\n|---|---|---|---|---|---|\n"
	n := float64(len(order))
	fmt.Fprintf(w, "### Verdict\n\nA row gets more samples for as long as golyze looks slower in wall time, and fails the run when it still does at the end. CPU time is only reported.\n\n- geomean wall time: %+.2f%%\n- geomean CPU time: %+.2f%%\n\n", 100*math.Expm1(wall/n), 100*math.Expm1(cpu/n))
	if slower {
		fmt.Fprintf(w, "golyze got slower:\n\n%s%s\n", header, failed.String())
		if open {
			fmt.Fprint(w, "For the rows that are slower so far, measuring stopped early: another row was slower to the end, or more rows looked slower than noise explains.\n\n")
		}
	} else {
		fmt.Fprintf(w, "None of the %d rows got slower.\n\n", len(order))
	}
	if passed.Len() > 0 {
		fmt.Fprintf(w, "<details><summary>Rows that did not get slower</summary>\n\nThe change is the one when the row passed. It is mostly noise, since a row passes after as few as %d samples.\n\n%s%s\n</details>\n", looks[0].samples, header, passed.String())
	}
	return slower, nil
}

func ms(sec float64) string { return fmt.Sprintf("%.0fms", sec*1000) }
