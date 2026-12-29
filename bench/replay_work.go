package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// replayWork is what golyze computed in the run after an edit. A package with an
// entry in the cache that did not hold is computed again. When its API, facts and
// issues are the same afterwards, the run would have been right without it.
type replayWork struct {
	Computed int `json:"computed"`
	Again    int `json:"again"`
	Needless int `json:"needless"`
	// NeedlessWhy counts the needless ones by what had changed in their
	// dependencies: "api", "facts", "api+facts", or "in a wave" for a package
	// that golyze computed only because one of its importers needed its types.
	NeedlessWhy map[string]int `json:"needlessWhy,omitempty"`
	// Relisted is why golyze listed the packages again. Empty when it did not.
	Relisted string `json:"relisted,omitempty"`
	// The milliseconds until the packages were listed, their entries looked up, the
	// misses computed, and the issues reported, each from the end of the one before.
	// They follow one another, so none can save more than its own.
	ListMS    float64 `json:"listMs"`
	LookupMS  float64 `json:"lookupMs"`
	ComputeMS float64 `json:"computeMs"`
	ReportMS  float64 `json:"reportMs"`
}

var (
	phaseLine = regexp.MustCompile(`^golyze: +(\d+)ms (reused the package listing|listed \d+ packages|looked up|wave \d+:|reported)`)
	listLine  = regexp.MustCompile(`ms listing: (.*)$`)
	waveLine  = regexp.MustCompile(`ms wave \d+: computed (\d+) packages`)
	missLine  = regexp.MustCompile(`ms miss (.+): (no entry|deps changed:.*)$`)
	againLine = regexp.MustCompile(`ms computed again (.+): api (same|new), facts (same|new), issues (same|new)$`)
)

func readWork(log string) replayWork {
	var w replayWork
	why := map[string]string{}
	last := 0.0
	for line := range strings.Lines(log) {
		line = strings.TrimRight(line, "\n")
		if m := phaseLine.FindStringSubmatch(line); m != nil {
			at, _ := strconv.ParseFloat(m[1], 64)
			took := at - last
			last = at
			switch m[2][:4] {
			case "reus", "list":
				w.ListMS += took
			case "look":
				w.LookupMS += took
			case "wave":
				w.ComputeMS += took
			case "repo":
				w.ReportMS += took
			}
		}
		if m := listLine.FindStringSubmatch(line); m != nil {
			w.Relisted = m[1]
		}
		if m := waveLine.FindStringSubmatch(line); m != nil {
			n, _ := strconv.Atoi(m[1])
			w.Computed += n
		} else if m := missLine.FindStringSubmatch(line); m != nil {
			var kinds []string
			for _, kind := range []string{"api", "facts", "list"} {
				if strings.Contains(m[2], " "+kind) {
					kinds = append(kinds, kind)
				}
			}
			why[m[1]] = cmp.Or(strings.Join(kinds, "+"), "other")
		} else if m := againLine.FindStringSubmatch(line); m != nil {
			w.Again++
			if m[2] == "same" && m[3] == "same" && m[4] == "same" {
				w.Needless++
				if w.NeedlessWhy == nil {
					w.NeedlessWhy = map[string]int{}
				}
				w.NeedlessWhy[cmp.Or(why[m[1]], "in a wave")]++
			}
		}
	}
	return w
}

func writeWork(out io.Writer, samples []ReplaySample) {
	fmt.Fprintln(out, "### Packages computed after an edit")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Again: those with an entry in the cache that did not hold. Needless: those of them whose API, facts and issues came out the same, and what had changed in their dependencies.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| Kind | Edits | Computed | Again | Needless | Why |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|")
	for _, k := range editKinds {
		n := 0
		sum := replayWork{NeedlessWhy: map[string]int{}}
		for _, s := range samples {
			if s.Kind != k {
				continue
			}
			n++
			sum.Computed += s.Computed
			sum.Again += s.Again
			sum.Needless += s.Needless
			for why, c := range s.NeedlessWhy {
				sum.NeedlessWhy[why] += c
			}
		}
		if n == 0 {
			continue
		}
		var why []string
		for w := range sum.NeedlessWhy {
			why = append(why, w)
		}
		slices.SortFunc(why, func(a, b string) int {
			return cmp.Or(cmp.Compare(sum.NeedlessWhy[b], sum.NeedlessWhy[a]), cmp.Compare(a, b))
		})
		for i, w := range why {
			why[i] = fmt.Sprintf("%s %d", w, sum.NeedlessWhy[w])
		}
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %s |\n", k, n, sum.Computed, sum.Again, sum.Needless, strings.Join(why, ", "))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "### Where the time goes after an edit")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "The phases follow one another, so making one faster saves at most its share. Other: the start and the end of the process.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "| Edits | Count | Mean | List packages | Look up | Compute | Report | Other |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|---|---|")
	row := func(name string, match func(ReplaySample) bool) {
		var n, wall, list, lookup, compute, report float64
		for _, s := range samples {
			if match(s) {
				n++
				wall += s.WallSec * 1000
				list, lookup, compute, report = list+s.ListMS, lookup+s.LookupMS, compute+s.ComputeMS, report+s.ReportMS
			}
		}
		if n > 0 {
			fmt.Fprintf(out, "| %s | %.0f | %.0fms | %.0fms | %.0fms | %.0fms | %.0fms | %.0fms |\n", name, n, wall/n, list/n, lookup/n, compute/n, report/n, (wall-list-lookup-compute-report)/n)
		}
	}
	row("all", func(ReplaySample) bool { return true })
	reasons := map[string]bool{}
	for _, s := range samples {
		reasons[s.Relisted] = true
	}
	for _, why := range slices.Sorted(maps.Keys(reasons)) {
		row(cmp.Or(why, "listing reused"), func(s ReplaySample) bool { return s.Relisted == why })
	}
	fmt.Fprintln(out)
}
