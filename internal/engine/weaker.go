package engine

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/report"
)

// ConfigPair is a configuration before a change and after it.
type ConfigPair struct {
	Was, Now *config.Config
	// At tells where to read a file that Was names, and Path where Now has one.
	At, Path func(file string) string
	// OldIDs has the new IDs of rules that the change renamed.
	OldIDs map[string]string
	// SameGoRules reports whether the change did no more to the Go rules in a
	// directory than give them other names.
	SameGoRules func(dir string) bool
}

// WeakerConfig lists what makes golyze check less with the configuration now.
func WeakerConfig(o Options, p ConfigPair, was, now *RuleReader) ([]report.Weaker, error) {
	to := func(id string) string { return cmp.Or(p.OldIDs[id], id) }
	none := func(string) (config.Level, bool) { return config.Off, false }
	before := p.Was.Summary().Renamed(to)
	// The globs of a file that both extend are the same ones after a move.
	from := func(in string) string {
		if in == "" {
			return ""
		}
		now := filepath.Dir(p.Path(filepath.Join(p.Was.Dir, filepath.FromSlash(in), config.FileName)))
		if rel, err := filepath.Rel(p.Now.Dir, now); err == nil {
			return filepath.ToSlash(rel)
		}
		return in
	}
	before.IgnoresIn = from(before.IgnoresIn)
	for i := range before.Overrides {
		before.Overrides[i].In = from(before.Overrides[i].In)
	}
	all := p.Now.Weaker([]config.Summary{before}, none, knownRule)
	var out []report.Weaker
	if len(all) > 0 {
		lost, left, err := p.fromExtends(o, all, to)
		if err != nil {
			return nil, err
		}
		out = append(lost, weakerLines(o, p.Now, left)...)
	}
	required := map[string]bool{}
	for _, id := range requiredRules(p.Was) {
		required[to(id)] = true
	}
	hashes := map[string][]string{}
	for _, part := range was.partsOf(p.Was.Dir, p.Was) {
		key := baseline.Renames(p.OldIDs).OfPart("", part).Key
		hashes[key] = append(hashes[key], part.Hash)
	}
	told := map[string]bool{}
	for _, part := range now.partsOf(o.Dir, p.Now) {
		k, _ := baseline.ParseRuleKey(part.Key)
		if k.Style || told[part.Key] || !required[part.Rule] || slices.Contains(hashes[part.Key], part.Hash) || part.Guess && len(hashes[part.Key]) == 0 {
			continue
		}
		name := part.Rule
		if part.Key == baseline.GoRules {
			if name = part.Key; p.SameGoRules(filepath.Dir(part.File)) {
				continue
			}
		}
		told[part.Key] = true
		w := report.Weaker{Pos: report.Position{Filename: part.File, Line: part.Line, Column: 1}, Text: name + " detects something else than before"}
		if part.Key != baseline.GoRules {
			w.Rule = part.Rule
		}
		out = append(out, w)
	}
	return out, nil
}

// WeakerGoMod lists the ignore directives that the go.mod of a module has more than
// it had in the directory was.
func WeakerGoMod(o Options, was, module string) ([]report.Weaker, error) {
	before, err := goModConfig(was)
	if err != nil {
		return nil, err
	}
	now, err := goModConfig(module)
	if err != nil {
		return nil, err
	}
	none := func(string) (config.Level, bool) { return config.Off, false }
	return weakerLines(o, now, now.Weaker([]config.Summary{before.Summary()}, none, knownRule)), nil
}

// weakerLines makes one line of the globs of an override that a rule is weaker for.
func weakerLines(o Options, c *config.Config, all []config.Weakening) []report.Weaker {
	type override struct {
		rule, source string
		line         int
		from, to     config.Level
	}
	var order []override
	where := map[override][]string{}
	for _, w := range all {
		key := override{w.Rule, w.Source, w.Line, w.From, w.To}
		if w.Rule == "" {
			key.rule = "\x00" + w.Where
		} else if w.Where == "" {
			key.line = -key.line
		}
		if _, ok := where[key]; !ok {
			order = append(order, key)
		}
		where[key] = append(where[key], w.Where)
	}
	var out []report.Weaker
	for _, k := range order {
		pos := placeOfLine(o, c, k.source, max(k.line, -k.line))
		w := report.Weaker{Pos: report.Position{Filename: pos.Filename, Line: pos.Line, Column: pos.Column}}
		globs := strings.Join(where[k], ", ")
		if strings.HasPrefix(k.rule, "\x00") {
			w.Text = globs + " is ignored"
		} else {
			w.Rule, w.Text = k.rule, fmt.Sprintf("%s went from %s to %s", k.rule, k.from, k.to)
			if globs != "" {
				w.Text += " in " + globs
			}
		}
		out = append(out, w)
	}
	return out
}

// fromExtends makes one line of what is weaker only because an entry of `extends` is
// gone, and returns the rest.
func (p ConfigPair) fromExtends(o Options, all []config.Weakening, to func(string) string) (lines []report.Weaker, left []config.Weakening, err error) {
	type entry struct{ file, now, name string }
	var gone []entry
	for _, file := range p.Was.Files {
		now := p.Path(file)
		if !slices.Contains(p.Now.Files, now) {
			continue
		}
		before, err := os.ReadFile(p.At(file))
		if err != nil {
			return nil, nil, err
		}
		after, err := os.ReadFile(now)
		if err != nil {
			return nil, nil, err
		}
		for _, name := range config.Extends(before) {
			if !slices.Contains(config.Extends(after), name) {
				gone = append(gone, entry{file, now, name})
			}
		}
	}
	none := func(string) (config.Level, bool) { return config.Off, false }
	without, prev := map[string][]string{}, p.Was
	by := map[string]int{} // key of a weakening → the entry that it is from
	levels := map[string]config.Level{}
	for i, e := range gone {
		without[e.file] = append(without[e.file], e.name)
		c, err := config.LoadWithout(p.Was.Path, p.At, without, Presets)
		if err != nil {
			return nil, nil, err
		}
		for _, w := range c.Weaker([]config.Summary{prev.Summary()}, none, knownRule) {
			w.Key = strings.Replace(w.Key, w.Rule, to(w.Rule), 1)
			by[w.Key], levels[w.Key] = i, w.To
		}
		prev = c
	}
	rules := make([]map[string]config.Level, len(gone))
	for _, w := range all {
		i, ok := by[w.Key]
		if !ok || w.Rule == "" || levels[w.Key] != w.To {
			left = append(left, w)
			continue
		}
		if rules[i] == nil {
			rules[i] = map[string]config.Level{}
		}
		if level, ok := rules[i][w.Rule]; !ok || w.To < level {
			rules[i][w.Rule] = w.To
		}
	}
	for i, e := range gone {
		if len(rules[i]) == 0 {
			continue
		}
		count := map[config.Level]int{}
		for _, level := range rules[i] {
			count[level]++
		}
		var said []string
		for _, level := range []config.Level{config.Off, config.Shadow, config.Warning} {
			n := count[level]
			if n == 0 {
				continue
			}
			what := fmt.Sprint(n)
			if len(said) == 0 {
				what += " rule"
				if n > 1 {
					what += "s"
				}
			}
			switch {
			case level != config.Off:
				what += " went to " + level.String()
			case n == 1:
				what += " is off"
			default:
				what += " are off"
			}
			said = append(said, what)
		}
		pos := placeOfLine(o, p.Now, e.now, 1)
		lines = append(lines, report.Weaker{
			Pos:  report.Position{Filename: pos.Filename, Line: pos.Line, Column: pos.Column},
			Text: e.name + " is no longer extended: " + strings.Join(said, ", "),
		})
	}
	return lines, left, nil
}
