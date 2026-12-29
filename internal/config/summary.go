package config

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/golyze/golyze/internal/escape"
)

// Summary is what of a configuration decides which rules check a file: the level of
// each rule once every `extends` is resolved, the overrides in their order, and
// `ignores`.
type Summary struct {
	// Rules leaves out those that are off.
	Rules     map[string]Level
	Overrides []SummaryOverride
	Ignores   []string
	// IgnoresIn is SummaryOverride.In of Ignores.
	IgnoresIn string
}

// SummaryOverride is an entry of `overrides`.
type SummaryOverride struct {
	// In is the directory that the globs are relative to, from that of the
	// configuration, when it is another one.
	In    string
	Files []string
	Rules map[string]Level
}

// Summary returns that of the configuration.
func (c *Config) Summary() Summary { return c.SummaryFrom(c.Dir) }

// SummaryFrom is Summary with the directories of the globs from dir, to compare it with
// that of a configuration there.
func (c *Config) SummaryFrom(dir string) Summary {
	out := Summary{Rules: map[string]Level{}}
	for id, r := range c.Rules {
		if r.Level != Off {
			out.Rules[id] = r.Level
		}
	}
	for _, o := range c.Overrides {
		in := SummaryOverride{In: o.dir.from(dir), Files: patterns(o.Files), Rules: map[string]Level{}}
		for id, r := range o.Rules {
			in.Rules[id] = r.Level
		}
		out.Overrides = append(out.Overrides, in)
	}
	if out.Ignores = patterns(c.Ignores); len(out.Ignores) > 0 {
		out.IgnoresIn = c.ignoresDir.from(dir)
	}
	return out
}

// Renamed returns the summary with other rule IDs. Of two rules that become one, the
// stricter level stays.
func (s Summary) Renamed(to func(id string) string) Summary {
	rename := func(rules map[string]Level) map[string]Level {
		out := map[string]Level{}
		for id, level := range rules {
			out[to(id)] = max(out[to(id)], level)
		}
		return out
	}
	s.Rules, s.Overrides = rename(s.Rules), slices.Clone(s.Overrides)
	for i := range s.Overrides {
		s.Overrides[i].Rules = rename(s.Overrides[i].Rules)
	}
	return s
}

// from names the directory from another one, "" for that one.
func (d *globDir) from(base string) string {
	if d == nil || d.path == base {
		return ""
	}
	dir := d.path
	base, err := filepath.Abs(base)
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
	// Where are the files, "" for all that no override is for. Their globs are
	// relative to In, a directory from that of the configuration, "" for that one.
	Where, In string
	// From is the level before, and To the one now. For `ignores` they are
	// Error and Off.
	From, To Level
	// Source and Line say where the weaker value is written, if it is.
	Source string
	Line   int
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
	return From(c.globs(), c.in)
}

// globs names the glob and those that it excludes.
func (c condition) globs() string {
	if !c.some {
		return ""
	}
	words := []string{quoted(c.glob)}
	for _, g := range c.except {
		words = append(words, "!"+quoted(g))
	}
	return strings.Join(words, " ")
}

// From names globs that are relative to dir, "" for the directory that needs no name.
func From(globs, dir string) string {
	if dir == "" {
		return globs
	}
	return globs + " from " + quoted(dir)
}

func quoted(s string) string {
	if s == "" || strings.ContainsAny(s, " \"") || escape.Needed(s) || !utf8.ValidString(s) {
		// Backslashes are doubled, so that a line break is not the glob `\n`.
		return `"` + escape.Text(strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)) + `"`
	}
	return s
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
func weaker(id string, now, was []leveled) []Weakening {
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
			found := Weakening{Key: key(where), Where: where.globs(), In: where.in, From: w.level, To: n.level, Line: n.at}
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

// Weaker lists how the configuration is weaker than the summary of another one. A
// rule that known is false for is left out.
func (c *Config) Weaker(was Summary, known func(id string) bool) []Weakening {
	ids := map[string]bool{ignoresKey: true}
	for id := range was.Rules {
		ids[id] = true
	}
	for _, o := range was.Overrides {
		for id := range o.Rules {
			ids[id] = true
		}
	}
	now := c.Summary()
	var out []Weakening
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		if id != ignoresKey && !known(id) {
			continue
		}
		found := weaker(id, now.levels(id), was.levels(id))
		for i := range found {
			found[i].Source, found[i].Line = c.written(id, found[i].Line)
		}
		out = append(out, found...)
	}
	return out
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
