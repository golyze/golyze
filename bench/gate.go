package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type gateOpts struct {
	scenarios []string
	golyze    string // the configuration of the scenarios without published analyzers
	published string // the one of publishedScenarios
	out       string
	least     int     // samples that every row gets, however early it could pass
	threshold float64 // smallest slowdown in percent that counts, when above the one of the look
	all       bool    // judge every row, also once the run has failed
}

// gate times golyze against golyze-base until it can tell for every row
// whether golyze got slower, or that the run fails. Unlike measure it goes over
// the rows again and again, each time only over those that still look slower.
// judgeRun reads the verdict from the samples.
func gate(c *Corpus, w Workdir, repos []Repo, tools []linter, o gateOpts) (err error) {
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(o.out, "meta.json"), runMeta(c, w, tools, measureOpts{scenarios: o.scenarios, procs: []int{0}, samples: max(o.least, looks[0].samples)})); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(o.out, "samples.jsonl"))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	enc := json.NewEncoder(f)
	var published []linter
	if hasPublished(o.scenarios) {
		if published, err = publishedTools(w, tools, o.published); err != nil {
			return err
		}
	}
	var rows []*gateRow
	// Not after the samples of each row: back at a text from before several edits,
	// golyze checks most of the repository again, untimed, for the next row.
	defer func() {
		for _, r := range rows {
			if r.original != nil {
				err = errors.Join(err, os.WriteFile(r.target, r.original, 0o644))
			}
		}
	}()
	var failed []error
	for _, r := range repos {
		logf("prepare %s", r.Name)
		more, err := gateRows(c, w, r, tools, published, o)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", r.Name, err))
		}
		rows = append(rows, more...)
	}
	open := rows
	for _, l := range looks {
		if l.samples < o.least {
			continue
		}
		slower := false
		var next []*gateRow
		for _, r := range open {
			samples, err := r.take(l.samples - len(r.times.head))
			for _, s := range samples {
				if err := enc.Encode(s); err != nil {
					return err
				}
				r.times.add(s)
			}
			if err != nil {
				failed = append(failed, fmt.Errorf("%s %s: %w", r.m.r.Name, r.name, err))
				continue
			}
			switch state, pct := r.times.judge(r.name, o.threshold); state {
			case rowOpen:
				next = append(next, r)
			case rowSlower:
				slower = true
				logf("%s %s is %.1f%% slower after %d samples", r.m.r.Name, r.name, pct, l.samples)
			}
		}
		open = next
		logf("after %d samples: %d of %d rows look slower", l.samples, len(open), len(rows))
		if len(open) == 0 {
			break
		}
		if !o.all && (slower || l.openRows > 0 && len(open) >= l.openRows) {
			logf("golyze got slower: not measuring any further")
			break
		}
	}
	return errors.Join(failed...)
}

// gateRow takes the samples of one scenario on one repository.
type gateRow struct {
	m        repoMeasurer
	name     string // of the scenario, with publishedPrefix
	scenario string // without it
	target   string // the file that an edit scenario changes
	original []byte
	times    rowTimes
}

// gateRows prepares a repository and returns its rows. With an error, those are
// the ones of the configuration, with or without published analyzers, that did
// not fail. The scenarios that share a cache start with a full one. Filling it
// also reads the sources from the disk, which would slow the first sample.
func gateRows(c *Corpus, w Workdir, r Repo, tools, published []linter, o gateOpts) ([]*gateRow, error) {
	if err := checkFreeSpace(w); err != nil {
		return nil, err
	}
	if err := fetchOne(c, w, r); err != nil {
		return nil, err
	}
	plain := repoMeasurer{c: c, w: w, r: r, tools: tools, o: measureOpts{golyze: o.golyze}}
	pub := repoMeasurer{c: c, w: w, r: r, tools: published, o: measureOpts{golyze: o.published}}
	if err := plain.fillBuildCache(); err != nil {
		return nil, err
	}
	var target string
	var original []byte
	if slices.ContainsFunc(o.scenarios, func(s string) bool { return editScenarios[strings.TrimPrefix(s, publishedPrefix)] != nil }) {
		pkgs, err := goList(c, w, r)
		if err != nil {
			return nil, err
		}
		if target, err = editTarget(pkgs); err != nil {
			return nil, err
		}
		if original, err = os.ReadFile(target); err != nil {
			return nil, err
		}
	}
	var rows []*gateRow
	for _, s := range o.scenarios {
		row := &gateRow{m: plain, name: s, scenario: strings.TrimPrefix(s, publishedPrefix)}
		if row.scenario != s {
			row.m = pub
		}
		if editScenarios[row.scenario] != nil {
			row.target, row.original = target, original
		}
		rows = append(rows, row)
	}
	warms := []gateRow{{m: pub, name: publishedPrefix + scenarioWarm, scenario: scenarioWarm}}
	// The samples of dev-cold leave a full cache themselves.
	if len(published) == 0 || o.scenarios[0] != scenarioDevCold {
		warms = append(warms, gateRow{m: plain, name: scenarioWarm, scenario: scenarioWarm})
	}
	var failed []error
	for _, warm := range warms {
		if err := warm.fillCaches(); err != nil {
			failed = append(failed, err)
			rows = slices.DeleteFunc(rows, func(r *gateRow) bool {
				return strings.HasPrefix(r.name, publishedPrefix) == strings.HasPrefix(warm.name, publishedPrefix)
			})
		}
	}
	return rows, errors.Join(failed...)
}

func (r *gateRow) fillCaches() error {
	for _, t := range r.m.tools {
		if err := removeAll(r.cache(t)); err != nil {
			return err
		}
		if _, err := r.lint(t); err != nil {
			return err
		}
	}
	return nil
}

// cache is the directory in which a tool keeps its results for the row. The
// published analyzers have one of their own, or every change between the two
// configurations would empty it, and so has ci-cold, whose Go build cache is
// another one.
func (r *gateRow) cache(t linter) string {
	name := t.name
	switch {
	case r.scenario == scenarioCICold:
		name += "-ci"
	case strings.HasPrefix(r.name, publishedPrefix):
		name += "-published"
	}
	return r.m.w.toolcache(name, r.m.r)
}

func (r *gateRow) lint(t linter) (runResult, error) {
	kind := "warm"
	if r.scenario == scenarioCICold {
		kind = "cold"
	}
	return lint(r.m.c, r.m.w, t, r.m.r, runOpts{golyze: r.m.o.golyze, cache: r.cache(t), gocache: r.m.w.gocache(kind, r.m.r)})
}

// take returns n more samples of either tool, and those before the error if
// there is one.
func (r *gateRow) take(n int) (out []Sample, err error) {
	edit := editScenarios[r.scenario]
	save := func(t linter, i int) error {
		// A nonce that was never used: the cache has not seen the content.
		return saveFile(r.target, edit(r.original, fmt.Sprintf("%d-%d-%s", time.Now().UnixNano(), i, t.name)))
	}
	// The scenario before left the cache of other content.
	untimed := 0
	switch {
	case edit != nil:
		untimed = 1
	case r.scenario == scenarioWarm:
		// The run after one that fills a cache is slower too, by 1 to 4%, and the
		// first sample is always golyze's.
		untimed = 2
	}
	for range untimed {
		for _, t := range r.m.tools {
			if edit != nil {
				if err := save(t, -1); err != nil {
					return nil, err
				}
			}
			if _, err := r.lint(t); err != nil {
				return nil, err
			}
		}
	}
	first := len(r.times.head)
	for i := first; i < first+n; i++ {
		for k := range r.m.tools {
			t := r.m.tools[(i+k)%len(r.m.tools)] // rotate so drift does not favor one tool
			switch {
			case edit != nil:
				// The cache matches the edit before this one, as it does for
				// someone who goes on editing a file.
				if err := save(t, i); err != nil {
					return out, err
				}
			case r.scenario == scenarioCICold:
				if err := removeAll(r.m.w.gocache("cold", r.m.r), r.cache(t)); err != nil {
					return out, err
				}
			case r.scenario == scenarioDevCold:
				if err := removeAll(r.cache(t)); err != nil {
					return out, err
				}
			}
			res, err := r.lint(t)
			out = append(out, newSample(r.m.r, t, r.name, i, res, err))
			if err != nil {
				return out, err
			}
		}
	}
	return out, nil
}
