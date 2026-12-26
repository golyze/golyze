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
	from, to string // versions of module
	out      string
}

// writeVersions writes what the rules of o.module report on repos with the
// module at o.to and not at o.from, and the other way round. What keeps the two
// from being compared goes into the file too: a new version that golyze's
// linters do not build with is a result.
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
	if len(repos) == 0 {
		return f, errors.New("no repository to compare")
	}
	build, read, exit := buildVetTool, readVet, 0
	args := func(bin string) []string { return []string{"go", "vet", "-vettool=" + bin, "-json"} }
	switch o.module {
	case xtoolsModule:
	case staticcheckModule:
		build, read, exit = buildStaticcheck, readStaticcheck, 1
		args = func(bin string) []string { return append([]string{bin}, staticcheckAll...) }
	default:
		return f, fmt.Errorf("no program runs the rules of %s: only those of %s and %s can be compared", o.module, xtoolsModule, staticcheckModule)
	}
	cache, err := os.MkdirTemp("", "golyze-bench-versions-")
	if err != nil {
		return f, err
	}
	defer func() { _ = os.RemoveAll(cache) }()
	reported := map[string]map[scheduled.Finding]int{}
	for i, version := range []string{o.from, o.to} {
		bin, err := filepath.Abs(w.bin([]string{"versions-from", "versions-to"}[i]))
		if err != nil {
			return f, err
		}
		if err := build(c, w, bin, version); err != nil {
			return f, err
		}
		reported[version] = map[scheduled.Finding]int{}
		for _, r := range repos {
			if err := fetchOne(c, w, r); err != nil {
				return f, fmt.Errorf("%s: %w", r.Name, err)
			}
			restore, err := disarmComments(w.repo(r))
			if err != nil {
				return f, errors.Join(err, restore())
			}
			out, err := runTool(c, w, r, cache, exit, args(bin)...)
			err = errors.Join(err, restore())
			if err != nil {
				return f, fmt.Errorf("%s with %s %s: %w", r.Name, o.module, version, err)
			}
			found, err := read(out)
			if err != nil {
				return f, fmt.Errorf("%s with %s %s: %w", r.Name, o.module, version, err)
			}
			dir, err := filepath.EvalSymlinks(w.repo(r)) // as the tools print it
			if err != nil {
				return f, err
			}
			logf("versions %s %s: %d", r.Name, version, len(found))
			for _, k := range found {
				file := k.File
				if rel, err := filepath.Rel(dir, file); err == nil {
					file = filepath.ToSlash(rel)
				}
				reported[version][scheduled.Finding{Repo: r.Name, File: file, Line: k.Line, Linter: k.Rule, Text: k.Text}]++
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
