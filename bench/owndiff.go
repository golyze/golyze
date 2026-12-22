package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/migrate"
)

// presets are golangci-lint's exclusion presets (pkg/result/processors/
// exclusion_presets.go at the pinned revision), as data.
var presets = map[string][]migrate.ExclusionRule{
	"comments": {
		{Linters: []string{"staticcheck"}, Text: "(ST1000|ST1020|ST1021|ST1022)"},
		{Linters: []string{"revive"}, Text: `exported (.+) should have comment( \(or a comment on this block\))? or be unexported`},
		{Linters: []string{"revive"}, Text: `package comment should be of the form "(.+)..."`},
		{Linters: []string{"revive"}, Text: `comment on exported (.+) should be of the form "(.+)..."`},
		{Linters: []string{"revive"}, Text: `should have a package comment`},
	},
	"std-error-handling": {
		{Linters: []string{"errcheck"}, Text: "(?i)Error return value of .((os\\.)?std(out|err)\\..*|.*Close|.*Flush|os\\.Remove(All)?|.*print(f|ln)?|os\\.(Un)?Setenv). is not checked"},
	},
	"common-false-positives": {
		{Linters: []string{"gosec"}, Text: "G103: Use of unsafe calls should be audited"},
		{Linters: []string{"gosec"}, Text: "G204: Subprocess launched with variable"},
		{Linters: []string{"gosec"}, Text: "G304: Potential file inclusion via variable"},
	},
	"legacy": {
		{Linters: []string{"govet"}, Text: "(possible misuse of unsafe.Pointer|should have signature)"},
		{Linters: []string{"staticcheck"}, Text: "SA4011"},
		{Linters: []string{"gosec"}, Text: "G104"},
		{Linters: []string{"gosec"}, Text: "(G301|G302|G307): Expect (directory permissions to be 0750|file permissions to be 0600) or less"},
	},
}

// OwnDiff compares golyze with golangci-lint under a repository's own
// configuration, at three stages.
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
		to = filepath.Join(cfgDir, to)
		if err := os.RemoveAll(to); err != nil {
			return nil, nil, err
		}
		report, err := exec.Command(golyze.bin, "migrate", "golangci-lint", "-config", config, "-o", to).CombinedOutput()
		if err != nil {
			return nil, nil, fmt.Errorf("golyze migrate: %v: %s", err, report)
		}
		cache, err := tempCache(w.toolcache("golyze", r) + "-owndiff")
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = os.RemoveAll(cache) }()
		res, err := lint(c, w, golyze, r, runOpts{golyze: to, cache: cache, gocache: w.gocache("warm", r)})
		if err != nil {
			return nil, nil, fmt.Errorf("golyze: %w", err)
		}
		return res.Report, report, nil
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
	for line := range strings.SplitSeq(strings.TrimSpace(string(report)), "\n") {
		if line != "" {
			d.Report = append(d.Report, strings.TrimPrefix(line, "golyze: not converted: "))
		}
	}
	// A linter golyze has but that reported nothing is ported too; the
	// migration report names the ones golyze lacks.
	missing := map[string]bool{}
	for _, line := range d.Report {
		if name, ok := strings.CutPrefix(line, "linter "); ok {
			missing[strings.TrimSuffix(name, ": golyze does not have it")] = true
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
	ex, err := newExcluder(g.Linters.Exclusions, repo, cfgDir)
	if err != nil {
		return nil, err
	}
	var kept []issueKey
	for _, k := range golyzeKeys {
		if !ex.excluded(k) {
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

type compiledRule struct {
	path, pathExcept, text, source *regexp.Regexp
	linters                        []string
}

type excluder struct {
	repo, cfgDir string
	rules        []compiledRule
	paths        []*regexp.Regexp
	pathsExcept  []*regexp.Regexp
	lines        map[string][]string
}

func newExcluder(ex migrate.Exclusions, repo, cfgDir string) (*excluder, error) {
	e := &excluder{repo: repo, cfgDir: cfgDir, lines: map[string][]string{}}
	compile := func(s string) (*regexp.Regexp, error) {
		if s == "" {
			return nil, nil
		}
		return regexp.Compile(s)
	}
	rules := slices.Clone(ex.Rules)
	for _, p := range ex.Presets {
		rules = append(rules, presets[p]...)
	}
	for _, r := range rules {
		var cr compiledRule
		var err error
		if cr.path, err = compile(r.Path); err != nil {
			return nil, err
		}
		if cr.pathExcept, err = compile(r.PathExcept); err != nil {
			return nil, err
		}
		if cr.text, err = compile(r.Text); err != nil {
			return nil, err
		}
		if cr.source, err = compile(r.Source); err != nil {
			return nil, err
		}
		cr.linters = r.Linters
		e.rules = append(e.rules, cr)
	}
	for _, p := range ex.Paths {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		e.paths = append(e.paths, re)
	}
	for _, p := range ex.PathsExcept {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, err
		}
		e.pathsExcept = append(e.pathsExcept, re)
	}
	return e, nil
}

// excluded applies golangci-lint's exclusion paths and rules to an issue.
func (e *excluder) excluded(k issueKey) bool {
	abs := filepath.Join(e.repo, k.File)
	rel, err := filepath.Rel(e.cfgDir, abs)
	if err != nil {
		rel = k.File
	}
	rel = filepath.ToSlash(rel)
	for _, p := range e.paths {
		if p.MatchString(rel) {
			return true
		}
	}
	if len(e.pathsExcept) > 0 && !slices.ContainsFunc(e.pathsExcept, func(p *regexp.Regexp) bool { return p.MatchString(rel) }) {
		return true
	}
	for _, r := range e.rules {
		if r.path == nil && r.pathExcept == nil && r.text == nil && r.source == nil && len(r.linters) == 0 {
			continue
		}
		if r.text != nil && !r.text.MatchString(k.Text) {
			continue
		}
		if r.path != nil && !r.path.MatchString(rel) {
			continue
		}
		if r.pathExcept != nil && r.pathExcept.MatchString(rel) {
			continue
		}
		if len(r.linters) > 0 && !slices.Contains(r.linters, k.Linter) {
			continue
		}
		if r.source != nil && !r.source.MatchString(e.line(abs, k.Line)) {
			continue
		}
		return true
	}
	return false
}

func (e *excluder) line(path string, n int) string {
	lines, ok := e.lines[path]
	if !ok {
		if f, err := os.Open(path); err == nil {
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 1<<20), 1<<26)
			for sc.Scan() {
				lines = append(lines, sc.Text())
			}
			_ = f.Close()
		}
		e.lines[path] = lines
	}
	if n < 1 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}
