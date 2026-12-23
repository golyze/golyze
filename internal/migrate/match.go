package migrate

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
)

// presetRules are golangci-lint's exclusion presets (pkg/result/processors/
// exclusion_presets.go at the revision bench/corpus.json pins).
var presetRules = map[string][]ExclusionRule{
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

// Finding is an issue as golangci-lint's exclusions see it.
type Finding struct {
	File         string // an absolute path
	Line         int
	Linter, Text string
}

// Matcher applies `linters.exclusions` the way golangci-lint does.
type Matcher struct {
	base    string // the directory golangci-lint matches paths from
	entries []entry
	paths   int // how many of them, the first ones, are about paths alone
	lines   map[string][][]byte
}

// entry is one exclusion: a path, all of paths-except, a rule or a preset.
type entry struct {
	name  string
	hides func(f Finding, rel string) bool
}

// NewMatcher reads the exclusions of the configuration in configDir.
func NewMatcher(g *Golangci, configDir string) (*Matcher, error) {
	return newMatcher(g.Linters.Exclusions, basePath(g, Options{ConfigDir: configDir}, func(string, ...any) {}))
}

// newMatcher makes the entries in the order that exclusions.convert counts
// them in.
func newMatcher(ex Exclusions, base string) (*Matcher, error) {
	m := &Matcher{base: base, lines: map[string][][]byte{}}
	add := func(name string, hides func(Finding, string) bool) { m.entries = append(m.entries, entry{name, hides}) }
	for _, p := range ex.Paths {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("linters.exclusions.paths: %w", err)
		}
		add(fmt.Sprintf("linters.exclusions.paths: %q", p), func(_ Finding, rel string) bool { return re.MatchString(rel) })
	}
	var except []*regexp.Regexp
	for _, p := range ex.PathsExcept {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("linters.exclusions.paths-except: %w", err)
		}
		except = append(except, re)
	}
	add("linters.exclusions.paths-except", func(_ Finding, rel string) bool {
		return len(except) > 0 && !slices.ContainsFunc(except, func(re *regexp.Regexp) bool { return re.MatchString(rel) })
	})
	m.paths = len(m.entries)
	for _, r := range ex.Rules {
		hides, err := m.rule(r)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.name(), err)
		}
		add(r.name(), hides)
	}
	for _, p := range ex.Presets {
		var rules []func(Finding, string) bool
		for _, r := range presetRules[p] {
			hides, err := m.rule(r)
			if err != nil {
				return nil, err
			}
			rules = append(rules, hides)
		}
		add("linters.exclusions.presets: "+p, func(f Finding, rel string) bool {
			return slices.ContainsFunc(rules, func(hides func(Finding, string) bool) bool { return hides(f, rel) })
		})
	}
	return m, nil
}

func (m *Matcher) rule(r ExclusionRule) (func(f Finding, rel string) bool, error) {
	compiled := map[string]*regexp.Regexp{}
	for _, expr := range []string{r.Path, r.PathExcept, r.Text, r.Source} {
		re, err := regexp.Compile(expr)
		if err != nil {
			return nil, err
		}
		compiled[expr] = re
	}
	matches := func(expr, s string) bool { return expr == "" || compiled[expr].MatchString(s) }
	return func(f Finding, rel string) bool {
		return (r.Text != "" || r.Source != "" || len(r.Linters) > 0) &&
			(len(r.Linters) == 0 || slices.Contains(r.Linters, f.Linter)) &&
			matches(r.Text, f.Text) && matches(r.Path, rel) &&
			(r.PathExcept == "" || !matches(r.PathExcept, rel)) &&
			(r.Source == "" || matches(r.Source, m.line(f.File, f.Line)))
	}, nil
}

// Excluded reports whether golangci-lint hides the issue.
func (m *Matcher) Excluded(f Finding) bool { return len(m.by(f)) > 0 }

// by lists, by index, the entries that hide the issue.
func (m *Matcher) by(f Finding) []int {
	rel, err := filepath.Rel(m.base, f.File)
	if err != nil {
		rel = f.File
	}
	rel = filepath.ToSlash(rel)
	var out []int
	for i, e := range m.entries {
		if e.hides(f, rel) {
			out = append(out, i)
		}
	}
	return out
}

func (m *Matcher) line(file string, n int) string {
	lines, ok := m.lines[file]
	if !ok {
		if data, err := os.ReadFile(file); err == nil {
			lines = bytes.Split(data, []byte("\n"))
		}
		m.lines[file] = lines
	}
	if n < 1 || n > len(lines) {
		return ""
	}
	return string(bytes.TrimSuffix(lines[n-1], []byte("\r")))
}
