package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// An oracle report is golangci-lint's output for one repository and
// configuration. It changes only when an input of its key changes, so it is
// computed once and reused by every differential run.
func oracleReport(c *Corpus, w Workdir, r Repo, gl linter, config string) (*Report, error) {
	cfg, err := os.ReadFile(config)
	if err != nil {
		return nil, err
	}
	bin, err := os.ReadFile(gl.bin)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	// The binary stands for its revision and its versions of the linters.
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%x\x00%v\x00%v\x00", r.Name, r.Rev, c.Go, sha256.Sum256(bin), c.Env, r.Env)
	h.Write(cfg)
	key := hex.EncodeToString(h.Sum(nil))[:16]
	path := filepath.Join(w.results(), "oracle", r.Name+"-"+key+".json")
	var rep Report
	if err := readJSON(path, &rep); err == nil {
		return &rep, nil
	}
	logf("oracle %s: running golangci-lint", r.Name)
	// Several differential runs may compute oracles at once.
	cache, err := tempCache(w.toolcache("golangci-lint", r) + "-oracle")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(cache) }()
	res, err := lint(c, w, gl, r, runOpts{config: config, cache: cache, gocache: w.gocache("warm", r)})
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return res.Report, writeJSON(path, res.Report)
}

type issueKey struct {
	File   string
	Line   int
	Linter string
	Text   string
}

type fileLine struct {
	file string
	line int
}

// RepoDiff compares golyze with the oracle on one repository.
type RepoDiff struct {
	Repo       string
	Matched    int
	OnlyGolyze []issueKey
	OnlyOracl  []issueKey
	// Collisions are differences on a line where both tools reported
	// something: golangci-lint keeps one issue per line, and which one
	// survives depends on its run order, not on the analysis.
	Collisions int
	ByLinter   map[string][3]int // matched, only golyze, only oracle
}

// keys normalizes paths to the repository root. golangci-lint prints paths
// relative to its configuration file, golyze prints absolute ones.
func keys(rep *Report, dir, configDir string) []issueKey {
	out := make([]issueKey, 0, len(rep.Issues))
	for _, is := range rep.Issues {
		f := is.Pos.Filename
		if !filepath.IsAbs(f) && !fileExists(filepath.Join(dir, f)) {
			f = filepath.Join(configDir, f)
		}
		if filepath.IsAbs(f) {
			if r, err := filepath.Rel(dir, f); err == nil {
				f = r
			}
		}
		out = append(out, issueKey{File: filepath.ToSlash(f), Line: is.Pos.Line, Linter: is.FromLinter, Text: is.Text})
	}
	return out
}

func compare(name string, golyze, oracle []issueKey) RepoDiff {
	d := RepoDiff{Repo: name, ByLinter: map[string][3]int{}}
	count := func(ks []issueKey) map[issueKey]int {
		m := map[issueKey]int{}
		for _, k := range ks {
			m[k]++
		}
		return m
	}
	g, o := count(golyze), count(oracle)
	lines := func(ks []issueKey) map[fileLine]bool {
		m := map[fileLine]bool{}
		for _, k := range ks {
			m[fileLine{k.File, k.Line}] = true
		}
		return m
	}
	gl, ol := lines(golyze), lines(oracle)
	add := func(linter string, i int) {
		v := d.ByLinter[linter]
		v[i]++
		d.ByLinter[linter] = v
	}
	for k, n := range g {
		m := min(n, o[k])
		d.Matched += m
		for range m {
			add(k.Linter, 0)
		}
		for range n - m {
			if ol[fileLine{k.File, k.Line}] {
				d.Collisions++
				continue
			}
			d.OnlyGolyze = append(d.OnlyGolyze, k)
			add(k.Linter, 1)
		}
	}
	for k, n := range o {
		for range n - min(n, g[k]) {
			if gl[fileLine{k.File, k.Line}] {
				d.Collisions++
				continue
			}
			d.OnlyOracl = append(d.OnlyOracl, k)
			add(k.Linter, 2)
		}
	}
	sortKeys(d.OnlyGolyze)
	sortKeys(d.OnlyOracl)
	return d
}

func sortKeys(ks []issueKey) {
	sort.Slice(ks, func(i, j int) bool {
		a, b := ks[i], ks[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Text < b.Text
	})
}

// diffRepos runs golyze on each repository and compares it with the oracle.
func diffRepos(c *Corpus, w Workdir, repos []Repo, golyze, gl linter, config, golyzeConfig string, out io.Writer) error {
	dir := filepath.Join(w.results(), "diff")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var all []RepoDiff
	for _, r := range repos {
		if err := fetchOne(c, w, r); err != nil {
			return fmt.Errorf("%s: %w", r.Name, err)
		}
		oracle, err := oracleReport(c, w, r, gl, config)
		if err != nil {
			return fmt.Errorf("%s: oracle: %w", r.Name, err)
		}
		cache, err := tempCache(w.toolcache("golyze", r) + "-diff")
		if err != nil {
			return err
		}
		res, err := lint(c, w, golyze, r, runOpts{golyze: golyzeConfig, cache: cache, gocache: w.gocache("warm", r)})
		_ = os.RemoveAll(cache)
		if err != nil {
			return fmt.Errorf("%s: golyze: %w", r.Name, err)
		}
		d := compare(r.Name, keys(res.Report, w.repo(r), filepath.Dir(config)), keys(oracle, w.repo(r), filepath.Dir(config)))
		if err := writeJSON(filepath.Join(dir, r.Name+".json"), d); err != nil {
			return err
		}
		all = append(all, d)
		logf("diff %s: matched %d, only golyze %d, only golangci-lint %d, collisions %d (%.2fs)",
			r.Name, d.Matched, len(d.OnlyGolyze), len(d.OnlyOracl), d.Collisions, res.Usage.Wall.Seconds())
	}
	writeDiffTable(out, all)
	return nil
}

func writeDiffTable(out io.Writer, all []RepoDiff) {
	fmt.Fprintln(out, "| Repo | Matched | Only golyze | Only golangci-lint | Same-line collisions | Agreement |")
	fmt.Fprintln(out, "|---|---|---|---|---|---|")
	var tm, tg, to, tc int
	byLinter := map[string][3]int{}
	for _, d := range all {
		tm, tg, to, tc = tm+d.Matched, tg+len(d.OnlyGolyze), to+len(d.OnlyOracl), tc+d.Collisions
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %s |\n", d.Repo, d.Matched, len(d.OnlyGolyze), len(d.OnlyOracl), d.Collisions, agreement(d.Matched, len(d.OnlyGolyze), len(d.OnlyOracl)))
		for l, v := range d.ByLinter {
			b := byLinter[l]
			for i := range v {
				b[i] += v[i]
			}
			byLinter[l] = b
		}
	}
	fmt.Fprintf(out, "| **total** | %d | %d | %d | %d | %s |\n\n", tm, tg, to, tc, agreement(tm, tg, to))
	fmt.Fprintln(out, "| Linter | Matched | Only golyze | Only golangci-lint | Agreement |")
	fmt.Fprintln(out, "|---|---|---|---|---|")
	names := make([]string, 0, len(byLinter))
	for l := range byLinter {
		names = append(names, l)
	}
	slices.Sort(names)
	for _, l := range names {
		v := byLinter[l]
		fmt.Fprintf(out, "| %s | %d | %d | %d | %s |\n", l, v[0], v[1], v[2], agreement(v[0], v[1], v[2]))
	}
}

func agreement(m, g, o int) string {
	if m+g+o == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(m)/float64(m+g+o))
}

// linterConfigs writes a golangci-lint configuration that enables only the
// given linters with their default settings, and the golyze configuration
// that enables what base, golyze-default.yaml, has of them.
func linterConfigs(w Workdir, base string, names []string) (string, string, error) {
	data, err := os.ReadFile(base)
	if err != nil {
		return "", "", err
	}
	var defaults struct{ Rules map[string]string }
	if err := yaml.Unmarshal(data, &defaults); err != nil {
		return "", "", fmt.Errorf("%s: %w", base, err)
	}
	slices.Sort(names)
	key := strings.Join(names, "+")
	if len(key) > 100 {
		// A long list would exceed the file system's name limit.
		key = fmt.Sprintf("%d-linters-%x", len(names), sha256.Sum256([]byte(key)))[:32]
	}
	dir := filepath.Join(w.results(), "linter-configs", key)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	var gl, golyze strings.Builder
	gl.WriteString("version: \"2\"\nrun:\n  tests: true\nlinters:\n  default: none\n  enable:\n")
	golyze.WriteString("rules:\n")
	for _, n := range names {
		fmt.Fprintf(&gl, "    - %s\n", n)
		before := golyze.Len()
		for _, id := range slices.Sorted(maps.Keys(defaults.Rules)) {
			if strings.HasPrefix(id, n+"/") {
				fmt.Fprintf(&golyze, "  %s: %s\n", id, defaults.Rules[id])
			}
		}
		if golyze.Len() == before {
			return "", "", fmt.Errorf("%s has no rule of %s", base, n)
		}
	}
	gl.WriteString("issues:\n  max-issues-per-linter: 0\n  max-same-issues: 0\n")
	config, golyzeConfig := filepath.Join(dir, "golangci.yml"), filepath.Join(dir, "golyze.yaml")
	if err := os.WriteFile(config, []byte(gl.String()), 0o644); err != nil {
		return "", "", err
	}
	return config, golyzeConfig, os.WriteFile(golyzeConfig, []byte(golyze.String()), 0o644)
}

// tempCache makes a fresh cache directory next to prefix.
func tempCache(prefix string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(prefix), 0o755); err != nil {
		return "", err
	}
	return os.MkdirTemp(filepath.Dir(prefix), filepath.Base(prefix)+"-")
}
