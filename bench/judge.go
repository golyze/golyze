package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Change is one benchstat row whose difference is both significant and at
// least the threshold.
type Change struct {
	Unit, Name string
	DeltaPct   float64
	P          string
}

// judge reads benchstat's CSV output (base column first) and returns the
// rows that changed. benchstat alone flags about one row in 25 of an A/A run
// as significant, each by under 2.2% on the CI runners, so a row counts only
// when its change also reaches thresholdPct.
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

// writeJudgement prints the verdict as Markdown and reports whether a row
// of gatingUnit got slower.
func writeJudgement(w io.Writer, changes []Change, geomeans map[string]float64, thresholdPct float64) (regressed bool) {
	fmt.Fprintf(w, "### Verdict\n\nRows count when benchstat finds them significant (p < 0.05) and they changed by at least %.0f%%. A slower %s (wall time) row fails the run; %s rows are reported only.\n\n", thresholdPct, gatingUnit, "cpu-sec/op")
	for _, u := range []string{"sec/op", "cpu-sec/op"} {
		if g, ok := geomeans[u]; ok {
			fmt.Fprintf(w, "- geomean %s: %+.2f%%\n", u, g)
		}
	}
	if len(changes) == 0 {
		fmt.Fprintln(w, "\nNo row changed.")
		return false
	}
	fmt.Fprintln(w, "\n| Unit | Benchmark | Change | p |\n|---|---|---|---|")
	for _, c := range changes {
		mark := "faster"
		if c.DeltaPct > 0 {
			mark = "slower"
			if c.Unit == gatingUnit {
				mark = "**slower**"
				regressed = true
			}
		}
		fmt.Fprintf(w, "| %s | %s | %+.2f%% %s | %s |\n", c.Unit, c.Name, c.DeltaPct, mark, c.P)
	}
	return regressed
}
