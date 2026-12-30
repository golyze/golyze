package main

import (
	"bufio"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Change is one benchstat row whose difference is both significant and at
// least the threshold.
type Change struct {
	Unit, Name string
	DeltaPct   float64
	P          string
	// AgainPct is the change in the second measurement of a slower row, nil
	// for a row that was measured once.
	AgainPct *float64
}

// slower reports whether the row fails the run.
func (c Change) slower() bool {
	return c.slowerAgain(againPct)
}

// slowerAgain reports whether golyze got slower in the row, by at least pct
// percent in the second measurement if there is one.
func (c Change) slowerAgain(pct float64) bool {
	return c.Unit == gatingUnit && c.DeltaPct > 0 && (c.AgainPct == nil || *c.AgainPct >= pct)
}

// judge reads benchstat's CSV output (base column first) and returns the
// rows that changed. benchstat alone finds rows of an A/A run significant, so
// a row counts only when its change also reaches thresholdPct. Noise still gets
// a row that far in many runs, so a slower one is measured again.
func judge(r io.Reader, thresholdPct float64) (changes []Change, geomeans map[string]float64, err error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	records, err := cr.ReadAll()
	if err != nil {
		return nil, nil, err
	}
	geomeans = map[string]float64{}
	unit := ""
	for _, rec := range records {
		if len(rec) < 7 {
			continue
		}
		if rec[0] == "" {
			if rec[1] != "" && rec[2] == "CI" {
				unit = rec[1]
			}
			continue
		}
		if rec[0] == "geomean" {
			base, err1 := strconv.ParseFloat(rec[1], 64)
			head, err2 := strconv.ParseFloat(rec[3], 64)
			if err1 == nil && err2 == nil && base > 0 {
				geomeans[unit] = (head/base - 1) * 100
			}
			continue
		}
		delta, p := rec[5], rec[6]
		if delta == "~" || delta == "" {
			continue
		}
		pct, err := strconv.ParseFloat(strings.TrimSuffix(delta, "%"), 64)
		if err != nil {
			return nil, nil, fmt.Errorf("benchstat row %q: delta %q: %w", rec[0], delta, err)
		}
		if math.Abs(pct) >= thresholdPct {
			changes = append(changes, Change{Unit: unit, Name: rec[0], DeltaPct: pct, P: p})
		}
	}
	if unit == "" {
		return nil, nil, fmt.Errorf("no benchstat table in the input")
	}
	return changes, geomeans, nil
}

// gatingUnit is the unit a slower row fails a run on. CPU time is only
// reported: the rows flagged without a cause so far were all CPU time, and
// some changes spend CPU time to cut wall time on purpose.
const gatingUnit = "sec/op"

// againDir is the directory of a run that holds the second measurement of
// the scenarios that looked slower.
const againDir = "again"

// againPct is how much slower, in percent, a row has to be in its second
// measurement to fail the run. That one takes up to four times the samples of
// the first (see bench.yaml): with as many as the first, one noisy row in six
// came out 1.5% slower again.
const againPct = 2.0

// openPct is how much slower, in percent, a row has to be in the samples of the
// second measurement so far to be measured further. It is under againPct, so
// that noise in the first of them does not clear a row that did get slower.
const openPct = 1.0

// slowerScenarios lists the scenarios to measure again, or further, for repo:
// those with a row of gatingUnit that every measurement so far found slower.
func slowerScenarios(changes []Change, repo string) (out []string) {
	for _, sc := range slices.Concat(allScenarios, publishedScenarios) {
		for _, c := range changes {
			if c.slowerAgain(openPct) && strings.HasPrefix(c.Name, camel(sc)+"/repo="+repo+"/") {
				out = append(out, sc)
				break
			}
		}
	}
	return out
}

// addAgain sets AgainPct from the second measurement in dir, if there is
// one. A slower row that it does not cover keeps failing the run.
func addAgain(dir string, changes []Change) error {
	f, err := os.Open(filepath.Join(dir, againDir, "samples.jsonl"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	head, base := map[string][]float64{}, map[string][]float64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var s Sample
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return err
		}
		if s.Error != "" {
			continue
		}
		switch s.Tool {
		case "golyze":
			head[rowName(s)] = append(head[rowName(s)], s.WallSec)
		case "golyze-base":
			base[rowName(s)] = append(base[rowName(s)], s.WallSec)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	for i, c := range changes {
		h, b := head[c.Name], base[c.Name]
		if c.Unit != gatingUnit || c.DeltaPct <= 0 || len(h) == 0 || len(b) == 0 {
			continue
		}
		pct := (median(h)/median(b) - 1) * 100
		changes[i].AgainPct = &pct
	}
	return nil
}

// writeJudgement prints the verdict as Markdown and reports whether a row
// of gatingUnit got slower.
func writeJudgement(w io.Writer, changes []Change, geomeans map[string]float64, thresholdPct float64) (regressed bool) {
	fmt.Fprintf(w, "### Verdict\n\nRows count when benchstat finds them significant (p < 0.05) and they changed by at least %.0f%%. A slower %s (wall time) row is measured again, longer while it still looks slower, and fails the run when it is at least %.1f%% slower then too; %s rows are reported only.\n\n", thresholdPct, gatingUnit, againPct, "cpu-sec/op")
	for _, u := range []string{"sec/op", "cpu-sec/op"} {
		if g, ok := geomeans[u]; ok {
			fmt.Fprintf(w, "- geomean %s: %+.2f%%\n", u, g)
		}
	}
	if len(changes) == 0 {
		fmt.Fprintln(w, "\nNo row changed.")
		return false
	}
	fmt.Fprintln(w, "\n| Unit | Benchmark | Change | p | Measured again |\n|---|---|---|---|---|")
	for _, c := range changes {
		mark := "faster"
		if c.DeltaPct > 0 {
			mark = "slower"
			if c.slower() {
				mark = "**slower**"
				regressed = true
			}
		}
		again := ""
		if c.AgainPct != nil {
			again = fmt.Sprintf("%+.2f%%", *c.AgainPct)
		}
		fmt.Fprintf(w, "| %s | %s | %+.2f%% %s | %s | %s |\n", c.Unit, c.Name, c.DeltaPct, mark, c.P, again)
	}
	return regressed
}
