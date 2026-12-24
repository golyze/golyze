package config

import (
	"maps"
	"slices"
	"strings"
)

// preset is a preset that a configuration extends, with what it holds now.
type preset struct {
	name  string
	rules map[string]Rule
}

func fromPreset(r Rule) bool { return strings.HasPrefix(r.Source, "golyze:") }

// recordedPresets lists, by preset, the rules that the configuration has only
// from presets. A rule of several is listed for each: it is gone with an upgrade
// only when the configuration still extends all of them.
func (c *Config) recordedPresets() map[string][]string {
	out := map[string][]string{}
	for _, p := range c.presets {
		for id := range p.rules {
			if fromPreset(c.Rules[id]) {
				out[p.name] = append(out[p.name], id)
			}
		}
	}
	for name, ids := range out {
		slices.Sort(ids)
		out[name] = slices.Compact(ids)
	}
	return out
}

// upgraded returns a recorded summary with what its presets hold now, so that a
// comparison shows only what was changed in the configuration itself. A rule of
// a preset that the configuration no longer extends stays as it was.
func (c *Config) upgraded(was Summary) Summary {
	now, extended := map[string]Level{}, map[string]bool{}
	for _, p := range c.presets {
		extended[p.name] = true
		for id, r := range p.rules {
			now[id] = r.Level
		}
	}
	rules := maps.Clone(was.Rules)
	for _, ids := range was.Presets {
		for _, id := range ids {
			if slices.ContainsFunc(presetsOf(was, id), func(name string) bool { return !extended[name] }) {
				continue
			}
			if delete(rules, id); now[id] != Off {
				rules[id] = now[id]
			}
		}
	}
	was.Rules = rules
	return was
}

func presetsOf(s Summary, id string) []string {
	var out []string
	for name, ids := range s.Presets {
		if slices.Contains(ids, id) {
			out = append(out, name)
		}
	}
	return out
}

func (c *Config) upgradedAll(was []Summary) []Summary {
	out := make([]Summary, len(was))
	for i, s := range was {
		out[i] = c.upgraded(s)
	}
	return out
}

// addPresets adds what another summary has from presets.
func (s *Summary) addPresets(more map[string][]string) {
	for name, ids := range more {
		if s.Presets == nil {
			s.Presets = map[string][]string{}
		}
		all := slices.Concat(s.Presets[name], ids)
		slices.Sort(all)
		s.Presets[name] = slices.Compact(all)
	}
}
