package config

import (
	"path/filepath"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestWeakerAfterAnUpgrade changes what presets hold between the record and the
// comparison: only what the configuration itself does differently is weaker.
func TestWeakerAfterAnUpgrade(t *testing.T) {
	type held map[string][]string
	presets := func(h held) Presets {
		return func(name string) (map[string]Rule, error) {
			out := map[string]Rule{}
			for _, id := range h[name] {
				out[id] = Rule{Level: Error, Source: name}
			}
			return out, nil
		}
	}
	before := held{"golyze:a": {"x/one", "x/two"}, "golyze:b": {"x/one"}}
	after := held{"golyze:a": {"x/two"}}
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
