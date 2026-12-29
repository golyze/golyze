package main

import (
	"cmp"
	"fmt"
	"io"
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
}

var (
	waveLine  = regexp.MustCompile(`ms wave \d+: computed (\d+) packages`)
	missLine  = regexp.MustCompile(`ms miss (.+): (no entry|deps changed:.*)$`)
	againLine = regexp.MustCompile(`ms computed again (.+): api (same|new), facts (same|new), issues (same|new)$`)
)

func readWork(log string) replayWork {
	var w replayWork
	why := map[string]string{}
	for line := range strings.Lines(log) {
		line = strings.TrimRight(line, "\n")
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
}
