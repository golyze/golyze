// Package migrate converts a golangci-lint v2 configuration into a golt
// configuration (see "Migration from .golangci.yml" in docs/design.md).
//
// Every enabled check is written out by its rule ID, so the result does not
// change when a golt preset grows. What golt cannot express in golt.yaml
// (exclusion rules by text or source, exclusion presets, formatters) is
// listed in the report: in golt it belongs in the baseline.
package migrate

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/wadackel/golt/internal/linters"
)

// Golangci is the part of golangci-lint's v2 configuration golt reads.
type Golangci struct {
	Version string `yaml:"version"`
	Run     struct {
		Tests     *bool    `yaml:"tests"`
		BuildTags []string `yaml:"build-tags"`
	} `yaml:"run"`
	Linters struct {
		Default    string                    `yaml:"default"`
		Enable     []string                  `yaml:"enable"`
		Disable    []string                  `yaml:"disable"`
		Settings   map[string]map[string]any `yaml:"settings"`
		Exclusions Exclusions                `yaml:"exclusions"`
	} `yaml:"linters"`
	Formatters struct {
		Enable []string `yaml:"enable"`
	} `yaml:"formatters"`
}

// Exclusions is golangci-lint's `linters.exclusions`.
type Exclusions struct {
	Generated   string          `yaml:"generated"`
	WarnUnused  bool            `yaml:"warn-unused"`
	Presets     []string        `yaml:"presets"`
	Rules       []ExclusionRule `yaml:"rules"`
	Paths       []string        `yaml:"paths"`
	PathsExcept []string        `yaml:"paths-except"`
}

// ExclusionRule is one entry of `linters.exclusions.rules`.
type ExclusionRule struct {
	Path       string   `yaml:"path"`
	PathExcept string   `yaml:"path-except"`
	Linters    []string `yaml:"linters"`
	Text       string   `yaml:"text"`
	Source     string   `yaml:"source"`
}

// Parse reads a golangci-lint configuration.
func Parse(data []byte) (*Golangci, error) {
	var g Golangci
	if err := yaml.Unmarshal(data, &g); err != nil {
		return nil, err
	}
	if g.Version != "2" {
		return nil, fmt.Errorf("golangci-lint configuration version %q: only version 2 is supported (run `golangci-lint migrate` first)", g.Version)
	}
	return &g, nil
}

// standard is golangci-lint's `linters.default: standard` set.
var standard = []string{"errcheck", "govet", "ineffassign", "staticcheck", "unused"}

// Result of a conversion.
type Result struct {
	YAML   []byte
	Report []string // what was not converted, one line each
}

// Convert builds golt.yaml from a golangci-lint configuration.
func Convert(g *Golangci) (*Result, error) {
	res := &Result{}
	note := func(format string, args ...any) { res.Report = append(res.Report, fmt.Sprintf(format, args...)) }
	enabled := map[string]bool{}
	switch g.Linters.Default {
	case "", "standard":
		for _, n := range standard {
			enabled[n] = true
		}
	case "none":
	case "all":
		for _, l := range linters.All() {
			if l.Name != "local" {
				enabled[l.Name] = true
			}
		}
		note("linters.default: all enables every linter golt has; golangci-lint's own list may differ")
	default:
		return nil, fmt.Errorf("linters.default: %q is not supported", g.Linters.Default)
	}
	for _, n := range g.Linters.Enable {
		enabled[n] = true
	}
	for _, n := range g.Linters.Disable {
		delete(enabled, n)
	}
	rules := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(enabled)) {
		l := linters.Get(name)
		if l == nil {
			note("linter %s: golt does not have it", name)
			continue
		}
		checks, err := l.FromGolangci(g.Linters.Settings[name])
		if err != nil {
			return nil, err
		}
		for _, check := range slices.Sorted(maps.Keys(checks)) {
			id := name + "/" + check
			if opts := checks[check]; len(opts) > 0 {
				rules[id] = map[string]any{"level": "error", "options": opts}
			} else {
				rules[id] = "error"
			}
		}
	}
	for name := range g.Linters.Settings {
		if !enabled[name] {
			note("linters.settings.%s: the linter is not enabled; settings dropped", name)
		}
	}
	out := map[string]any{"rules": rules}
	if g.Run.Tests != nil && !*g.Run.Tests {
		out["ignores"] = []string{"**/*_test.go"}
	}
	if len(g.Run.BuildTags) > 0 {
		out["builds"] = map[string]any{"default": map[string]any{"tags": g.Run.BuildTags}}
	}
	ex := g.Linters.Exclusions
	switch ex.Generated {
	case "", "strict":
	case "lax":
		note("linters.exclusions.generated: lax; golt excludes only files with the `// Code generated ... DO NOT EDIT.` header (strict); list other generated files in `ignores`")
	default:
		note("linters.exclusions.generated: %s; golt always excludes files with the `// Code generated ... DO NOT EDIT.` header", ex.Generated)
	}
	for _, p := range ex.Presets {
		note("linters.exclusions.presets: %s belongs in the baseline", p)
	}
	for _, r := range ex.Rules {
		note("linters.exclusions.rules: %s belongs in the baseline", r.describe())
	}
	for _, p := range ex.Paths {
		note("linters.exclusions.paths: %q is a regular expression; write it as an `ignores` glob", p)
	}
	for _, p := range ex.PathsExcept {
		note("linters.exclusions.paths-except: %q is a regular expression; write it as a `!` glob", p)
	}
	for _, f := range g.Formatters.Enable {
		note("formatters: %s is a formatter; golt does not format code", f)
	}
	sort.Strings(res.Report)
	var buf bytes.Buffer
	buf.WriteString("# Converted from .golangci.yml by `golt migrate golangci-lint`.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return nil, err
	}
	res.YAML = buf.Bytes()
	return res, nil
}

func (r ExclusionRule) describe() string {
	var parts []string
	for _, kv := range [][2]string{{"path", r.Path}, {"path-except", r.PathExcept}, {"text", r.Text}, {"source", r.Source}} {
		if kv[1] != "" {
			parts = append(parts, fmt.Sprintf("%s %q", kv[0], kv[1]))
		}
	}
	if len(r.Linters) > 0 {
		parts = append(parts, "linters "+strings.Join(r.Linters, ","))
	}
	return strings.Join(parts, ", ")
}
