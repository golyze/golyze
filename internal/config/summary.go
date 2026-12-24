package config

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/gone"
)

// Summary is a configuration as the baseline records it: the level of each rule
// once every `extends` is resolved, the overrides in their order, and `ignores`.
type Summary struct {
	// Rules leaves out those that are off.
	Rules     map[string]Level  `yaml:"rules,omitempty"`
	Overrides []SummaryOverride `yaml:"overrides,omitempty"`
	Ignores   []string          `yaml:"ignores,omitempty"`
	// IgnoresIn is SummaryOverride.In of Ignores.
	IgnoresIn string `yaml:"ignores-in,omitempty"`
	// Presets has, by preset, the rules whose level is the one of the preset. It
	// tells a rule that an upgrade took out of a preset from one turned off.
	Presets map[string][]string `yaml:"presets,omitempty"`
}

// SummaryOverride is an entry of `overrides`.
type SummaryOverride struct {
	// In is the directory that the globs are relative to, from that of the
	// configuration, when it is another one.
	In    string           `yaml:"in,omitempty"`
	Files []string         `yaml:"files"`
	Rules map[string]Level `yaml:"rules"`
	// Preset: presets leave the rules out of these files, no entry of a file does.
	Preset bool `yaml:"preset,omitempty"`
}

// MarshalYAML writes the name of the level.
func (l Level) MarshalYAML() (any, error) { return l.String(), nil }

// UnmarshalYAML reads the name of a level.
func (l *Level) UnmarshalYAML(n *yaml.Node) (err error) {
	*l, err = parseLevel(n.Value)
	return err
}

// Summary returns what the baseline records of the configuration.
func (c *Config) Summary() Summary {
	out := Summary{Rules: map[string]Level{}, Presets: c.recordedPresets()}
	for id, r := range c.Rules {
		if r.Level != Off {
			out.Rules[id] = r.Level
		}
	}
	for _, o := range c.Overrides {
		in := SummaryOverride{In: c.from(o.dir), Files: patterns(o.Files), Rules: map[string]Level{}, Preset: o.preset}
		for id, r := range o.Rules {
			in.Rules[id] = r.Level
		}
		out.Overrides = append(out.Overrides, in)
	}
	if out.Ignores = patterns(c.Ignores); len(out.Ignores) > 0 {
		out.IgnoresIn = c.from(c.ignoresDir)
	}
	return out
}

// Renamed returns the summary with other rule IDs, and with the presets that golyze
// renamed under their new names. Of two rules that become one, the stricter level
// stays.
func (s Summary) Renamed(to func(id string) string) Summary {
	rename := func(rules map[string]Level) map[string]Level {
		if rules == nil {
			return nil
		}
		out := map[string]Level{}
		for id, level := range rules {
			out[to(id)] = max(out[to(id)], level)
		}
		return out
	}
	// Of two that become one, the level can be the one that golyze.yaml gave.
	fromPresets, own := slices.Concat(slices.Collect(maps.Values(s.Presets))...), map[string]bool{}
	for id := range s.Rules {
		if !slices.Contains(fromPresets, id) {
			own[to(id)] = true
		}
	}
	isOwn := func(id string, _ Level) bool { return own[id] }
	s.Rules, s.Overrides = rename(s.Rules), slices.Clone(s.Overrides)
	for i := range s.Overrides {
		s.Overrides[i].Rules = rename(s.Overrides[i].Rules)
		if s.Overrides[i].Preset {
			maps.DeleteFunc(s.Overrides[i].Rules, isOwn)
		}
	}
	presets := s.Presets
	if presets != nil { // an empty map differs from none where summaries are compared
		s.Presets = map[string][]string{}
	}
	for name, ids := range presets {
		if f, ok := gone.Preset(name); ok && f.Now != "" {
			name = f.Now
		}
		for _, id := range ids {
			if !own[to(id)] {
				s.addPresets(map[string][]string{name: {to(id)}})
			}
		}
	}
	return s
}

func (c *Config) from(globs *globDir) string {
	if globs == nil || globs.path == c.Dir {
		return ""
	}
	dir := globs.path
	base, err := filepath.Abs(c.Dir)
	if err != nil {
		return filepath.ToSlash(dir)
	}
	if dir, err = filepath.Abs(dir); err != nil || dir == base {
		return ""
	}
	if rel, err := filepath.Rel(base, dir); err == nil {
		dir = rel
	}
	return filepath.ToSlash(dir)
}

func patterns(globs []Glob) []string {
	var out []string
	for _, g := range globs {
		out = append(out, g.Pattern)
	}
	return out
}

// ignoresKey stands for `ignores` where a rule ID would.
const ignoresKey = "ignores"

// Weakening is one way in which a configuration is weaker than a summary.
type Weakening struct {
	// Key names it, such as `errcheck/unchecked-error in **/*_test.go`.
	Key string
	// Rule is the rule whose level is lower, or "" for `ignores`.
	Rule string
	// Where are the files, "" for all that no override is for.
	Where string
	// From is the level before, and To the one now. For `ignores` they are
	// Error and Off.
	From, To Level
	// Source and Line say where the weaker value is written, if it is.
	Source string
	Line   int
}

// of is the rule ID, or ignoresKey.
func (w Weakening) of() string { return cmp.Or(w.Rule, ignoresKey) }

// Concerns reports whether the key of another weakening is about the same rule,
// or like this one about `ignores`.
func (w Weakening) Concerns(key string) bool {
	return key == w.of() || strings.HasPrefix(key, w.of()+" ")
}

// condition is when an entry applies to a file: glob matches it and none of
// except does. The zero value applies to every file, unlike one with the glob "",
// which matches none.
type condition struct {
	some     bool
	in, glob string
	except   []string
}

// String names the files so that two conditions never have the same name.
func (c condition) String() string {
	if !c.some {
		return ""
	}
	quoted := func(s string) string {
		if s == "" || strings.ContainsAny(s, " \"") || strings.ContainsFunc(s, func(r rune) bool { return !strconv.IsPrint(r) }) {
			return strconv.Quote(s)
		}
		return s
	}
	words := []string{quoted(c.glob)}
	for _, g := range c.except {
		words = append(words, "!"+quoted(g))
	}
	if c.in != "" {
		words = append(words, "from", quoted(c.in))
	}
	return strings.Join(words, " ")
}

// leveled is a level that applies under a condition. at is the index of its
// override, or of its glob for `ignores`, and -1 without a condition.
type leveled struct {
	when  condition
	level Level
	at    int
}

// levels lists what decides the level of a rule, or whether files are ignored:
// of the entries that apply to a file, the last one.
func (s Summary) levels(id string) []leveled {
	if id == ignoresKey {
		out := []leveled{{level: Error, at: -1}}
		return append(out, conditions(s.IgnoresIn, s.Ignores, func(i int) leveled { return leveled{level: Off, at: i} })...)
	}
	out := []leveled{{level: s.Rules[id], at: -1}}
	for i, o := range s.Overrides {
		if level, ok := o.Rules[id]; ok {
			out = append(out, conditions(o.In, o.Files, func(int) leveled { return leveled{level: level, at: i} })...)
		}
	}
	return out
}

// conditions takes a list of globs apart, of which a file must match one that
// no later glob with "!" takes back.
func conditions(in string, globs []string, entry func(i int) leveled) []leveled {
	var out []leveled
	for i, g := range globs {
		if strings.HasPrefix(g, "!") {
			continue
		}
		e := entry(i)
		e.when = condition{some: true, in: in, glob: g}
		for _, later := range globs[i+1:] {
			if taken, ok := strings.CutPrefix(later, "!"); ok && !slices.Contains(e.when.except, taken) {
				e.when.except = append(e.when.except, taken)
			}
		}
		slices.Sort(e.when.except)
		out = append(out, e)
	}
	return out
}

// weaker lists where now can give a file a lower level than was does. Which
// files a glob matches is not looked at, only whether two globs are the same: it
// can list a change that is none for any path, and misses no weaker one.
func weaker(id string, now, was []leveled, accepted func(key string) (Level, bool)) []Weakening {
	if slices.EqualFunc(now, was, func(a, b leveled) bool {
		return a.level == b.level && a.when.some == b.when.some && a.when.in == b.when.in && a.when.glob == b.when.glob && slices.Equal(a.when.except, b.when.except)
	}) {
		return nil
	}
	key := func(c condition) string {
		switch {
		case id == ignoresKey:
			return id + " " + c.String()
		case !c.some:
			return id
		}
		return id + " in " + c.String()
	}
	allows := func(c condition, level Level) bool {
		least, ok := accepted(key(c))
		return ok && least <= level
	}
	var out []Weakening
	for i, n := range now {
		for j, w := range was {
			if n.level >= w.level || !meet(n.when, w.when, now[i+1:], was[j+1:]) {
				continue
			}
			where := n.when
			if !where.some {
				where = w.when
			}
			if allows(where, n.level) || w.when.some && allows(w.when, n.level) {
				continue
			}
			found := Weakening{Key: key(where), Where: where.String(), From: w.level, To: n.level, Line: n.at}
			if id != ignoresKey {
				found.Rule = id
			}
			k := slices.IndexFunc(out, func(o Weakening) bool { return o.Key == found.Key })
			switch {
			case k < 0:
				out = append(out, found)
			case found.To < out[k].To:
				found.From = max(found.From, out[k].From)
				out[k] = found
			default:
				out[k].From = max(found.From, out[k].From)
			}
		}
	}
	return out
}

// meet reports whether a file can match both conditions and none of the later
// entries, as far as the names of the globs tell.
//
// It starts with a file that matches every glob but those that a condition
// excludes. An entry that would apply takes away its glob, since the globs in
// its except are gone by then, and this goes on until none applies.
func meet(a, b condition, later ...[]leveled) bool {
	type glob struct{ in, pattern string }
	without := map[glob]bool{}
	for _, c := range []condition{a, b} {
		for _, g := range c.except {
			without[glob{c.in, g}] = true
		}
	}
	for changed := true; changed; {
		changed = false
		for _, entries := range later {
			for _, e := range entries {
				g := glob{e.when.in, e.when.glob}
				if without[g] || slices.ContainsFunc(e.when.except, func(x string) bool { return !without[glob{e.when.in, x}] }) {
					continue
				}
				without[g], changed = true, true
			}
		}
	}
	applies := func(c condition) bool { return !c.some || !without[glob{c.in, c.glob}] }
	return applies(a) && applies(b)
}

// Weaker lists how the configuration is weaker than what was accepted: one of
// the summaries for each rule, and the levels that accepted has for the keys of
// weakenings. A rule that known is false for is left out.
func (c *Config) Weaker(was []Summary, accepted func(key string) (Level, bool), known func(id string) bool) []Weakening {
	now := c.Summary()
	was = c.upgradedAll(was)
	var out []Weakening
	for _, id := range recorded(was) {
		if id != ignoresKey && !known(id) {
			continue
		}
		least := now.least(id, was, accepted)
		for i := range least {
			least[i].Source, least[i].Line = c.written(id, least[i].Line)
		}
		out = append(out, least...)
	}
	return out
}

// least returns the weakenings of a rule against the summary that leaves the
// fewest.
func (s Summary) least(id string, was []Summary, accepted func(key string) (Level, bool)) []Weakening {
	var out []Weakening
	for i, w := range was {
		found := weaker(id, s.levels(id), w.levels(id), accepted)
		if len(found) == 0 {
			return nil
		}
		if i == 0 || len(found) < len(out) {
			out = found
		}
	}
	return out
}

// recorded lists, sorted, the rules that summaries have, and ignoresKey.
func recorded(summaries []Summary) []string {
	ids := map[string]bool{ignoresKey: true}
	for _, s := range summaries {
		for id := range s.Rules {
			ids[id] = true
		}
		for _, o := range s.Overrides {
			for id := range o.Rules {
				ids[id] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(ids))
}

// written returns the place of leveled.at.
func (c *Config) written(id string, at int) (string, int) {
	switch {
	case id == ignoresKey && at >= 0:
		return c.Ignores[at].Source, c.Ignores[at].Line
	case at >= 0:
		r := c.Overrides[at].Rules[id]
		return r.Source, r.Line
	}
	r := c.Rules[id]
	return r.Source, r.Line
}

// Tightened returns the summary to record instead of was: the configuration as
// it is, but for the rules, and `ignores`, that are weaker than what was
// accepted. Those stay as they were, and are listed.
func (c *Config) Tightened(was []Summary, accepted func(key string) (Level, bool), known func(id string) bool) (Summary, []Weakening) {
	left := c.Weaker(was, accepted, known)
	kept := map[string]bool{}
	for _, w := range left {
		kept[w.of()] = true
	}
	out := c.Summary().only(func(id string) bool { return !kept[id] })
	old := Loosest(c.upgradedAll(was)).only(func(id string) bool { return kept[id] })
	maps.Copy(out.Rules, old.Rules)
	out.addPresets(old.Presets)
	out.Overrides = append(out.Overrides, old.Overrides...)
	if kept[ignoresKey] {
		out.Ignores, out.IgnoresIn = old.Ignores, old.IgnoresIn
	}
	return out, left
}

// Loosest makes one summary of several, with each rule from the one that all
// others are at least as strict as, or else the first.
func Loosest(all []Summary) Summary {
	if len(all) == 1 {
		return all[0]
	}
	out := Summary{Rules: map[string]Level{}}
	none := func(string) (Level, bool) { return Off, false }
	for _, id := range recorded(all) {
		from := all[max(0, slices.IndexFunc(all, func(s Summary) bool {
			return !slices.ContainsFunc(all, func(o Summary) bool { return len(weaker(id, o.levels(id), s.levels(id), none)) > 0 })
		}))].only(func(other string) bool { return other == id })
		maps.Copy(out.Rules, from.Rules)
		out.addPresets(from.Presets)
		out.Overrides = append(out.Overrides, from.Overrides...)
		if id == ignoresKey {
			out.Ignores, out.IgnoresIn = from.Ignores, from.IgnoresIn
		}
	}
	return out
}

// only returns the summary with the rules that want returns true for, and with
// `ignores` when it does for ignoresKey.
func (s Summary) only(want func(id string) bool) Summary {
	out := Summary{Rules: map[string]Level{}}
	for id, level := range s.Rules {
		if want(id) {
			out.Rules[id] = level
		}
	}
	for _, o := range s.Overrides {
		in := SummaryOverride{In: o.In, Files: o.Files, Rules: map[string]Level{}, Preset: o.Preset}
		for id, level := range o.Rules {
			if want(id) {
				in.Rules[id] = level
			}
		}
		if len(in.Rules) > 0 {
			out.Overrides = append(out.Overrides, in)
		}
	}
	for name, ids := range s.Presets {
		if ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !want(id) }); len(ids) > 0 {
			out.addPresets(map[string][]string{name: ids})
		}
	}
	if want(ignoresKey) {
		out.Ignores, out.IgnoresIn = s.Ignores, s.IgnoresIn
	}
	return out
}
