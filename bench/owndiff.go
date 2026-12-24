package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/migrate"
)

// OwnDiff compares golyze with golangci-lint under a repository's own
// configuration, at three stages. The golyze is golyzeHonoring in all of them.
type OwnDiff struct {
	Repo string
	// Analyzers compares golyze with golangci-lint run without exclusion
	// rules, presets and paths: what the analyzers report.
	Analyzers RepoDiff
	// Final compares golangci-lint's real output with golyze's output after
	// the same exclusions, applied here the way golangci-lint applies them.
	Final RepoDiff
	// Migrated compares golangci-lint's real output with golyze's under the
	// configuration `golyze migrate golangci-lint` writes. What only
	// golangci-lint reports was lost to an exclusion that became wider.
	Migrated RepoDiff
	// NotPorted counts the analyzer-stage issues of linters golyze lacks,
	// which the comparisons leave out.
	NotPorted map[string]int
	Report    []string // what `golyze migrate golangci-lint` printed
}

// counts is a stage as a table cell.
func (d RepoDiff) counts() string {
	return fmt.Sprintf("%d / %d / %d", d.Matched, len(d.OnlyGolyze), len(d.OnlyOracl))
}

// ownDiff runs the comparison for each repository.
func ownDiff(c *Corpus, w Workdir, repos []Repo, golyze, gl linter, out io.Writer) error {
	var all []OwnDiff
	var skipped []string
	for _, r := range repos {
		if err := checkFreeSpace(w); err != nil {
			return err
		}
		d, err := ownDiffOne(c, w, r, golyze, gl)
		if !slices.Contains(r.Groups, "speed") {
			// Only the speed group is measured again; keeping every diag
			// repository's build cache would not fit on the disk.
			w.dropGocaches(r)
		}
		if err != nil {
			// One repository failing (no configuration, a v1 configuration,
			// a tool error) leaves the others comparable.
			logf("owndiff %s: skipped: %v", r.Name, err)
			skipped = append(skipped, fmt.Sprintf("%s: %v", r.Name, firstLine(err.Error())))
			continue
		}
		if err := writeJSON(filepath.Join(w.results(), "owndiff", r.Name+".json"), d); err != nil {
			return err
		}
		logf("owndiff %s: analyzers %s, final %s, migrated %s, not ported %d", r.Name,
			d.Analyzers.counts(), d.Final.counts(), d.Migrated.counts(), sum(d.NotPorted))
		all = append(all, *d)
	}
	fmt.Fprintln(out, "| Repo | Analyzers: matched / only golyze / only golangci-lint | Final: matched / only golyze / only golangci-lint | Migrated: matched / only golyze / only golangci-lint | Not ported |")
	fmt.Fprintln(out, "|---|---|---|---|---|")
	row := func(name string, stages [3]RepoDiff, notPorted int) {
		fmt.Fprintf(out, "| %s |", name)
		for _, s := range stages {
			fmt.Fprintf(out, " %s (%s) |", s.counts(), agreement(s.Matched, len(s.OnlyGolyze), len(s.OnlyOracl)))
		}
		fmt.Fprintf(out, " %d |\n", notPorted)
	}
	var total [3]RepoDiff
	np := 0
	for _, d := range all {
		stages := [3]RepoDiff{d.Analyzers, d.Final, d.Migrated}
		row(d.Repo, stages, sum(d.NotPorted))
		for i, s := range stages {
			total[i].Matched += s.Matched
			total[i].OnlyGolyze = append(total[i].OnlyGolyze, s.OnlyGolyze...)
			total[i].OnlyOracl = append(total[i].OnlyOracl, s.OnlyOracl...)
		}
		np += sum(d.NotPorted)
	}
	row("**total**", total, np)
	if len(skipped) > 0 {
		fmt.Fprintf(out, "\nSkipped:\n\n")
		for _, s := range skipped {
			fmt.Fprintf(out, "- %s\n", s)
		}
	}
	return nil
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

func ownDiffOne(c *Corpus, w Workdir, r Repo, golyze, gl linter) (*OwnDiff, error) {
	if err := fetchOne(c, w, r); err != nil {
		return nil, err
	}
	own := ownConfig(w, r)
	if own == "" {
		return nil, fmt.Errorf("no golangci-lint configuration")
	}
	return ownDiffAt(c, w, r, own, golyze, func(config string) (*Report, error) { return oracleReport(c, w, r, gl, config) })
}

// ownDiffAt compares golyze with golangci-lint under the configuration own,
// in the repository's directory; oracle runs golangci-lint with a variant
// of it.
func ownDiffAt(c *Corpus, w Workdir, r Repo, own string, golyze linter, oracle func(config string) (*Report, error)) (*OwnDiff, error) {
	data, err := os.ReadFile(own)
	if err != nil {
		return nil, err
	}
	g, err := migrate.Parse(data)
	if err != nil {
		return nil, err
	}
	cfgDir := filepath.Dir(own)
	// Both variants sit next to the original, since golangci-lint matches
	// exclusion paths relative to the configuration file.
	final, err := writeVariant(data, filepath.Join(cfgDir, ".golangci.golyze-final.yml"), false)
	if err != nil {
		return nil, err
	}
	raw, err := writeVariant(data, filepath.Join(cfgDir, ".golangci.golyze-raw.yml"), true)
	if err != nil {
		return nil, err
	}
	finalRep, err := oracle(final)
	if err != nil {
		return nil, fmt.Errorf("oracle: %w", err)
	}
	rawRep, err := oracle(raw)
	if err != nil {
		return nil, fmt.Errorf("raw oracle: %w", err)
	}
	// migrated runs golyze with what the configuration converts to.
	migrated := func(config, to string) (*Report, []byte, error) {
		// With -o -, the globs are relative to the directory it runs in.
		to = filepath.Join(w.repo(r), to)
		cache, err := tempCache(w.toolcache("golyze", r) + "-owndiff")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = os.RemoveAll(cache) }()
		// It lints as well, to compare the conversion with the exclusions. With
		// -o - it leaves the comments of the clone to the runs that follow.
		var converted, report bytes.Buffer
		convert := command{
			dir:    w.repo(r),
			env:    c.env(w, r, map[string]string{"GOCACHE": w.gocache("warm", r), "GOPROXY": "off", "GOLYZE_CACHE": cache}),
			args:   []string{golyze.bin, "migrate", "golangci-lint", "-config", config, "-o", "-"},
			stdout: &converted, stderr: &report, timeout: 30 * time.Minute,
		}
		// 2 with a file: it wrote it, but could not lint every package.
		if u, err := convert.run(); err != nil || u.Exit != 0 && (u.Exit != 2 || converted.Len() == 0) {
			return nil, nil, fmt.Errorf("golyze migrate: exit %d: %v: %s", u.Exit, err, report.Bytes())
		}
		if err := os.WriteFile(to, converted.Bytes(), 0o644); err != nil {
			return nil, nil, err
		}
		res, err := lint(c, w, golyze, r, runOpts{golyze: to, cache: cache, gocache: w.gocache("warm", r)})
		if err != nil {
			return nil, nil, fmt.Errorf("golyze: %w", err)
		}
		return res.Report, report.Bytes(), nil
	}
	rawGolyze, _, err := migrated(raw, ".golyze-bench-raw.yaml")
	if err != nil {
		return nil, err
	}
	ownGolyze, report, err := migrated(own, ".golyze-bench.yaml")
	if err != nil {
		return nil, err
	}
	d := &OwnDiff{Repo: r.Name, NotPorted: map[string]int{}}
	d.Report = strings.Split(strings.TrimSpace(string(report)), "\n")
	// A linter golyze has but that reported nothing is ported too; the
	// migration report names the ones golyze lacks.
	missing := map[string]bool{"nolintlint": true} // it becomes rules about golyze's comments
	for _, line := range d.Report {
		if name, ok := strings.CutSuffix(strings.TrimSpace(line), ": golyze does not have it"); ok {
			missing[strings.TrimPrefix(name, "linter ")] = true
		}
	}
	split := func(ks []issueKey, count bool) []issueKey {
		var out []issueKey
		for _, k := range ks {
			if missing[k.Linter] {
				if count {
					d.NotPorted[k.Linter]++
				}
				continue
			}
			out = append(out, k)
		}
		return out
	}
	repo := w.repo(r)
	golyzeKeys := keys(rawGolyze, repo, cfgDir)
	rawKeys := split(keys(rawRep, repo, cfgDir), true)
	finalKeys := split(keys(finalRep, repo, cfgDir), false)
	d.Analyzers = compare(r.Name, golyzeKeys, rawKeys)
	ex, err := migrate.NewMatcher(g, cfgDir)
	if err != nil {
		return nil, err
	}
	var kept []issueKey
	for _, k := range golyzeKeys {
		if !ex.Excluded(migrate.Finding{File: filepath.Join(repo, k.File), Line: k.Line, Linter: k.Linter, Text: k.Text}) {
			kept = append(kept, k)
		}
	}
	d.Final = compare(r.Name, kept, finalKeys)
	d.Migrated = compare(r.Name, keys(ownGolyze, repo, cfgDir), finalKeys)
	return d, nil
}

// writeVariant writes the configuration with golangci-lint's output
// thinning and fixing off and, for the raw variant, without exclusion
// rules, presets and paths. With `fix`, golangci-lint would edit the
// repository and drop the issues it fixed.
func writeVariant(data []byte, path string, raw bool) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	issues, _ := doc["issues"].(map[string]any)
	if issues == nil {
		issues = map[string]any{}
	}
	issues["max-issues-per-linter"] = 0
	issues["max-same-issues"] = 0
	delete(issues, "fix")
	doc["issues"] = issues
	delete(doc, "output")
	if raw {
		if l, ok := doc["linters"].(map[string]any); ok {
			if ex, ok := l["exclusions"].(map[string]any); ok {
				for _, k := range []string{"rules", "presets", "paths", "paths-except"} {
					delete(ex, k)
				}
			}
		}
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	return path, os.WriteFile(path, b, 0o644)
}
