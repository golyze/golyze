package config

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestWeakerAfterAnUpgrade changes what presets hold between the record and the
// comparison: only what the configuration itself does differently is weaker.
func TestWeakerAfterAnUpgrade(t *testing.T) {
	type held map[string][]string
	presets := func(h held) Presets {
		return func(preset string) (map[string]Rule, error) {
			out := map[string]Rule{}
			for _, id := range h[preset] {
				name, notInTests := strings.CutSuffix(id, " not in tests")
				out[name] = Rule{Level: Error, Source: preset, NotInTests: notInTests}
			}
			return out, nil
		}
	}
	before := held{"golyze:a": {"x/one", "x/two"}, "golyze:b": {"x/one"}, "golyze:c": {"x/two"}, "golyze:d": {"x/two not in tests"}}
	after := held{"golyze:a": {"x/two"}, "golyze:c": {"x/two not in tests"}, "golyze:d": {"x/two"}}
	const own = "extends: [golyze:a]\nrules:\n  x/one: error\n"
	for _, tc := range []struct {
		name, was, now string
		upgrade        bool
		want           []string
	}{
		{"upgrade", "extends: [golyze:a]", "extends: [golyze:a]", true, nil},
		{"upgrade of two presets", "extends: [golyze:a, golyze:b]", "extends: [golyze:a, golyze:b]", true, nil},
		{"rule turned off", "extends: [golyze:a]", "extends: [golyze:a]\nrules: {x/two: off}", true, []string{"x/two"}},
		{"rule turned off without an upgrade", "extends: [golyze:a]", "extends: [golyze:a]\nrules: {x/one: off}", false, []string{"x/one"}},
		{"rule turned off in some files", "extends: [golyze:a]", "extends: [golyze:a]\noverrides: [{files: [gen/**], rules: {x/two: off}}]", true, []string{"x/two in gen/**"}},
		{"preset removed", "extends: [golyze:a]", "rules: {}", true, []string{"x/one", "x/two"}},
		{"one of two presets removed", "extends: [golyze:a, golyze:b]", "extends: [golyze:a]", true, []string{"x/one"}},
		{"own entry of the rule stays", own, own, true, nil},
		{"own entry of the rule removed", own, "extends: [golyze:a]", true, []string{"x/one"}},
		{"upgrade that leaves a rule out of tests", "extends: [golyze:c]", "extends: [golyze:c]", true, nil},
		{"upgrade that adds a rule in tests", "extends: [golyze:d]", "extends: [golyze:d]", true, nil},
		{"preset that has the rule in tests removed", "extends: [golyze:c]", "extends: [golyze:d]", false, []string{"x/two in **/*_test.go"}},
		{"preset that has it only outside tests removed", "extends: [golyze:d]", "rules: {}", true, []string{"x/two"}},
		{"own entry in tests too removed", "extends: [golyze:d]\nrules: {x/two: error}", "extends: [golyze:d]", false, []string{"x/two in **/*_test.go"}},
		{"own entry instead of the preset's", "extends: [golyze:c]", "extends: [golyze:d]\nrules: {x/two: error}", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "golyze.yaml")
			load := func(data string, h held) *Config {
				c, err := Parse(path, []byte(data), presets(h))
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			data, err := yaml.Marshal(load(tc.was, before).Summary())
			if err != nil {
				t.Fatal(err)
			}
			var was Summary
			if err := yaml.Unmarshal(data, &was); err != nil {
				t.Fatal(err)
			}
			h := before
			if tc.upgrade {
				h = after
			}
			now := load(tc.now, h)
			none, all := func(string) (Level, bool) { return Off, false }, func(string) bool { return true }
			var got []string
			for _, w := range now.Weaker([]Summary{was}, none, all) {
				got = append(got, w.Key)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("weaker: %q, want %q", got, tc.want)
			}
			// What a compaction records leaves the same findings, no more and no less.
			tightened, _ := now.Tightened([]Summary{was}, none, all)
			got = nil
			for _, w := range now.Weaker([]Summary{tightened}, none, all) {
				got = append(got, w.Key)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("weaker than the compacted record: %q, want %q", got, tc.want)
			}
		})
	}
}

// An entry of the file for a rule replaces the limit that a preset has for it.
func TestRuleNotInTests(t *testing.T) {
	dir := t.TempDir()
	presets := func(name string) (map[string]Rule, error) {
		return map[string]Rule{"x/one": {Level: Error, Source: name, NotInTests: true}}, nil
	}
	write(t, dir, "base.yaml", "extends: [golyze:a]\n")
	for data, inTests := range map[string]Level{
		"extends: [golyze:a]":                             Off,
		"extends: [./base.yaml]":                          Off,
		"extends: [golyze:a]\nrules: {x/one: warning}":    Warning,
		"extends: [./base.yaml]\nrules: {x/one: warning}": Warning,
		"extends: [golyze:a]\noverrides: [{files: [a/*_test.go], rules: {x/one: warning}}]": Warning,
	} {
		c, err := Parse(filepath.Join(dir, "golyze.yaml"), []byte(data), presets)
		if err != nil {
			t.Fatal(err)
		}
		if r, _ := c.RuleFor("x/one", filepath.Join(dir, "a", "a_test.go")); r.Level != inTests {
			t.Errorf("%s: %s in tests, want %s", data, r.Level, inTests)
		}
		if r, _ := c.RuleFor("x/one", filepath.Join(dir, "a", "a.go")); r.Level == Off {
			t.Errorf("%s: off outside tests", data)
		}
	}
}

// An upgrade can rename a preset and take a rule out of it at once.
func TestWeakerAfterAPresetWasRenamed(t *testing.T) {
	presets := func(name string) (map[string]Rule, error) {
		return map[string]Rule{"govet/printf": {Level: Error, Source: name}}, nil
	}
	c, err := Parse(filepath.Join(t.TempDir(), "golyze.yaml"), []byte("extends: [golyze:govet]"), presets)
	if err != nil {
		t.Fatal(err)
	}
	was := Summary{
		// golyze.yaml gave vet/assign its level, and the preset the one of govet/assign.
		Rules:     map[string]Level{"vet/printf": Error, "vet/shadow": Error, "vet/copylocks": Error, "vet/assign": Error, "govet/assign": Warning, "vet/slog": Error, "govet/slog": Error},
		Presets:   map[string][]string{"golyze:vet": {"vet/printf", "vet/shadow", "govet/assign", "vet/slog", "govet/slog"}},
		Overrides: []SummaryOverride{{Files: []string{testFiles}, Rules: map[string]Level{"govet/assign": Off, "vet/printf": Off}, Preset: true}},
	}
	was = was.Renamed(func(id string) string { return "govet/" + strings.SplitN(id, "/", 2)[1] })
	if want := map[string]Level{"govet/printf": Off}; !maps.Equal(was.Overrides[0].Rules, want) {
		t.Errorf("the preset limits %v, want %v", was.Overrides[0].Rules, want)
	}
	var got []string
	for _, w := range c.Weaker([]Summary{was}, func(string) (Level, bool) { return Off, false }, func(string) bool { return true }) {
		got = append(got, w.Key)
	}
	if want := []string{"govet/assign", "govet/copylocks"}; !slices.Equal(got, want) {
		t.Errorf("weaker: %q, want %q", got, want)
	}
}

// Summaries from before and after a change are compared, also those without presets.
func TestRenamedKeepsASummary(t *testing.T) {
	for _, data := range []string{"rules: {x/one: error}", "extends: [golyze:a]\noverrides: [{files: [a], rules: {x/one: off}}]"} {
		c, err := Parse(filepath.Join(t.TempDir(), "golyze.yaml"), []byte(data), func(name string) (map[string]Rule, error) {
			return map[string]Rule{"x/one": {Level: Error, Source: name, NotInTests: true}}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Summary().Renamed(func(id string) string { return id }); !reflect.DeepEqual(got, c.Summary()) {
			t.Errorf("%s: %+v, want %+v", data, got, c.Summary())
		}
	}
}
