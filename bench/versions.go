package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/scheduled"
)

type versionsOpts struct {
	module   string
	from, to string   // versions of module
	linters  []string // golangci-lint's names
	config   string
	out      string
}

// writeVersions writes what the linters report on repos with module at o.to and
// not at o.from, and the other way round. What keeps the two from being compared
// goes into the file too: a new version that golangci-lint does not build with
// is a result.
func writeVersions(c *Corpus, w Workdir, repos []Repo, o versionsOpts) error {
	f, err := versionFindings(c, w, repos, o)
	if err != nil {
		logf("versions: %v", err)
		f = scheduled.Findings{Error: strings.ReplaceAll(err.Error(), string(w), ".bench")}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(o.out, append(data, '\n'), 0o644)
}

func versionFindings(c *Corpus, w Workdir, repos []Repo, o versionsOpts) (scheduled.Findings, error) {
	var f scheduled.Findings
	if len(repos) == 0 || len(o.linters) == 0 {
		return f, errors.New("no repository or no linter to compare")
	}
	reported := map[string]map[scheduled.Finding]int{}
	for i, version := range []string{o.from, o.to} {
		gl := linter{name: "golangci-lint", bin: w.bin([]string{"golangci-lint-from", "golangci-lint-to"}[i])}
		if err := buildGolangci(c, w, gl.bin, map[string]string{o.module: version}); err != nil {
			return f, err
		}
		reported[version] = map[scheduled.Finding]int{}
		for _, r := range repos {
			if err := fetchOne(c, w, r); err != nil {
				return f, fmt.Errorf("%s: %w", r.Name, err)
			}
			cache, err := tempCache(w.toolcache("golangci-lint", r) + "-findings")
			if err != nil {
				return f, err
			}
			res, err := lint(c, w, gl, r, runOpts{config: o.config, enable: o.linters, cache: cache, gocache: w.gocache("warm", r)})
			_ = os.RemoveAll(cache)
			if err != nil {
				return f, fmt.Errorf("%s with %s %s: %w", r.Name, o.module, version, err)
			}
			logf("versions %s %s: %d", r.Name, version, len(res.Report.Issues))
			for _, k := range keys(res.Report, w.repo(r), filepath.Dir(o.config)) {
				if k.Linter == "typecheck" { // the linters skipped the package
					return f, fmt.Errorf("%s with %s %s: %s:%d: %s", r.Name, o.module, version, k.File, k.Line, k.Text)
				}
				reported[version][scheduled.Finding{Repo: r.Name, File: k.File, Line: k.Line, Linter: k.Linter, Text: k.Text}]++
			}
		}
	}
	for _, r := range repos {
		f.Repos = append(f.Repos, r.Name)
	}
	for _, n := range reported[o.to] {
		f.Total += n
	}
	f.New = more(reported[o.to], reported[o.from])
	f.Gone = more(reported[o.from], reported[o.to])
	return f, nil
}

// more returns the findings that a has more often than b, sorted.
func more(a, b map[scheduled.Finding]int) []scheduled.Finding {
	var out []scheduled.Finding
	for _, f := range slices.SortedFunc(maps.Keys(a), scheduled.Finding.Compare) {
		for range a[f] - b[f] {
			out = append(out, f)
		}
	}
	return out
}
