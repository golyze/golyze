package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// buildTimeLimit is how many times as long as its base golyze may take to
// build with Go rules. The wait comes once and not after an edit, so only a
// large slowdown is worth a look.
const buildTimeLimit = 1.25

// buildTimes times how long the golyzes of tools take to build themselves with
// the published analyzers: with an empty Go build cache, as the first run of a
// user does, and again with what that build left in it. Module downloads are
// not timed. It fails when golyze is over buildTimeLimit times golyze-base.
func buildTimes(tools []linter, config string, samples int, out io.Writer) error {
	tmp, err := os.MkdirTemp("", "golyze-bench-buildtime-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	built, cache := filepath.Join(tmp, "out"), filepath.Join(tmp, "gocache")
	// Downloads the modules.
	if err := buildPublished(tools[0].bin, config, built); err != nil {
		return err
	}
	if err := os.Setenv("GOCACHE", cache); err != nil {
		return err
	}
	kinds := []string{"empty", "warm"}
	times := map[string]map[string][]float64{}
	for _, t := range tools {
		times[t.name] = map[string][]float64{}
	}
	for i := range samples {
		for j := range tools {
			t := tools[(i+j)%len(tools)]
			for _, kind := range kinds {
				start := time.Now()
				if err := buildPublished(t.bin, config, built); err != nil {
					return err
				}
				times[t.name][kind] = append(times[t.name][kind], time.Since(start).Seconds())
			}
			if err := os.RemoveAll(cache); err != nil {
				return err
			}
		}
	}
	table, slower := buildTimeTable(kinds, times)
	if _, err := io.WriteString(out, table); err != nil {
		return err
	}
	if len(slower) > 0 {
		return fmt.Errorf("golyze takes over %.2f times as long as golyze-base to build with Go rules, with the Go build cache %s", buildTimeLimit, strings.Join(slower, " and "))
	}
	return nil
}

// buildTimeTable compares the median times of golyze and golyze-base, in
// seconds by tool and kind, and returns the kinds that are over the limit.
func buildTimeTable(kinds []string, times map[string]map[string][]float64) (string, []string) {
	var b strings.Builder
	var slower []string
	b.WriteString("| Go build cache | golyze-base | golyze | Ratio |\n|---|---|---|---|\n")
	for _, kind := range kinds {
		base, head := median(times["golyze-base"][kind]), median(times["golyze"][kind])
		fmt.Fprintf(&b, "| %s | %.1fs | %.1fs | %.2f |\n", kind, base, head, head/base)
		if head > base*buildTimeLimit {
			slower = append(slower, kind)
		}
	}
	return b.String(), slower
}
