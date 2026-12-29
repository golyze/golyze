package engine

import (
	"cmp"
	"fmt"
	"go/version"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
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

// WeakerConfig lists what makes golyze check less with the configuration now. The
// globs that a rule is weaker for are apart, for WeakerGlobs to make lines of
// those of every configuration together.
func WeakerConfig(o Options, p ConfigPair, was, now *RuleReader) (out []report.Weaker, globs []WeakerGlob, err error) {
	to := func(id string) string { return cmp.Or(p.OldIDs[id], id) }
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
	all := p.Now.Weaker(before, knownRule)
	if len(all) > 0 {
		lost, left, err := p.fromExtends(o, all, to)
		if err != nil {
			return nil, nil, err
		}
		out, globs = lost, weakerGlobs(o, p.Now, left)
	}
	required := map[string]bool{}
	for _, id := range requiredRules(p.Was) {
		required[to(id)] = true
	}
	hashes := map[string][]string{}
	for _, part := range was.partsOf(p.Was.Dir, p.Was, requiredRules(p.Was)) {
		key := part.key(to(part.Rule))
		hashes[key] = append(hashes[key], part.Hash)
	}
	told := map[string]bool{}
	for _, part := range now.partsOf(o.Dir, p.Now, requiredRules(p.Now)) {
		key := part.key(part.Rule)
		if told[key] || !required[part.Rule] || slices.Contains(hashes[key], part.Hash) || part.Guess && len(hashes[key]) == 0 {
			continue
		}
		if part.Go && p.SameGoRules(filepath.Dir(part.File)) {
			continue
		}
		told[key] = true
		w := report.Weaker{Pos: report.Position{Filename: part.File, Line: part.Line, Column: 1}}
		if part.Go {
			// golyze cannot tell which rule uses a function, so it cannot say what
			// detects something else.
			w.Text = "the code of the Go rules changed: check that no older rule detects less"
		} else {
			w.Rule, w.Text = part.Rule, part.Rule+" detects something else than before"
		}
		out = append(out, w)
	}
	return out, globs, nil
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
	return WeakerGlobs(weakerGlobs(o, now, now.Weaker(before.Summary(), knownRule))), nil
}

// LowerGoMod is what a change lowered in a go.mod.
type LowerGoMod struct {
	// Weaker has a line for each version that turns rules off.
	Weaker []report.Weaker
	// From has the versions before: of the `go` line under "", and of the
	// modules that go.mod still requires under their paths.
	From map[string]string
}

// LoweredGoMod compares the go.mod of a module with the one that it had in the
// directory was. configs are those that apply in the module.
func LoweredGoMod(was, module string, configs []*config.Config) LowerGoMod {
	out := LowerGoMod{From: map[string]string{}}
	before, now := moduleFile(was), moduleFile(module)
	if before == nil || now == nil {
		return out
	}
	// restored is go.mod with what the change lowered as it was, so that a
	// premise that a raised version ends does not count.
	restored := *now
	from, to := goLine(before), goLine(now)
	if version.Compare("go"+to, "go"+from) < 0 {
		out.From[""] = from
		restored.Go = before.Go
	}
	restored.Require = slices.Clone(now.Require)
	type required struct {
		version string
		line    int
	}
	versions := map[string]required{}
	for _, r := range now.Require {
		versions[r.Mod.Path] = required{r.Mod.Version, r.Syntax.Start.Line}
	}
	dropped := map[string]string{}
	for _, r := range before.Require {
		have, ok := versions[r.Mod.Path]
		switch {
		case !ok:
			dropped[r.Mod.Path] = r.Mod.Version
		case semver.Compare(have.version, r.Mod.Version) < 0:
			out.From[r.Mod.Path] = r.Mod.Version
		default:
			continue
		}
		restored.Require = append(restored.Require, r) // the last one counts
	}
	if len(out.From) == 0 && len(dropped) == 0 {
		return out
	}

	off := map[string]map[string]bool{} // rules, by the key of From
	add := func(c *config.Config, rules map[string]config.Rule) {
		for id, r := range rules {
			if r.Level < config.Warning {
				continue
			}
			because := ""
			if pr := c.Rules[id].Premise; pr != nil {
				failure := pr.Check(now)
				if failure == nil || pr.Check(&restored) != nil {
					continue
				}
				because = failure.Module
			} else {
				chk, err := linters.Lookup(id)
				if err != nil || chk.NeedsGo() == "" {
					continue
				}
				needs := "go" + chk.NeedsGo()
				if version.Compare("go"+from, needs) < 0 || version.Compare("go"+to, needs) >= 0 {
					continue
				}
			}
			if off[because] == nil {
				off[because] = map[string]bool{}
			}
			off[because][id] = true
		}
	}
	for _, c := range configs {
		add(c, c.Rules)
		for _, o := range c.Overrides {
			add(c, o.Rules)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(off)) {
		line, text := 1, ""
		switch {
		case path == "":
			if now.Go != nil {
				line = now.Go.Syntax.Start.Line
			}
			text = fmt.Sprintf("go went from %s to %s", from, to)
		case dropped[path] != "":
			text = fmt.Sprintf("%s %s is no longer required", path, dropped[path])
		default:
			line = versions[path].line
			text = fmt.Sprintf("%s went from %s to %s", path, out.From[path], versions[path].version)
		}
		rules := "1 rule is off"
		if n := len(off[path]); n > 1 {
			rules = fmt.Sprintf("%d rules are off", n)
		}
		out.Weaker = append(out.Weaker, report.Weaker{
			Pos:  report.Position{Filename: filepath.Join(module, "go.mod"), Line: line, Column: 1},
			Text: text + ": " + rules,
		})
	}
	return out
}

// RaisedGo is a go.mod whose `go` line a change raised.
type RaisedGo struct {
	Pos report.Position
	// Was is the path that the module had before the change.
	Was, From, To string
}

// RaisedGoLine compares the go.mod of a module with the one that it had in the
// directory was. It returns nil unless the version is higher.
func RaisedGoLine(was, module string) *RaisedGo {
	before, now := moduleFile(was), moduleFile(module)
	if before == nil || before.Module == nil || now == nil || now.Go == nil {
		return nil
	}
	from, to := goLine(before), goLine(now)
	if version.Compare("go"+to, "go"+from) <= 0 {
		return nil
	}
	return &RaisedGo{
		Pos: report.Position{Filename: filepath.Join(module, "go.mod"), Line: now.Go.Syntax.Start.Line, Column: 1},
		Was: before.Module.Mod.Path, From: from, To: to,
	}
}

// goLine returns the version of a go.mod, which is 1.16 without a line.
func goLine(f *modfile.File) string {
	if f.Go == nil {
		return "1.16"
	}
	return f.Go.Version
}

// WeakerGlob is one glob that a rule is weaker for, or with no rule, one that is
// ignored now.
type WeakerGlob struct {
	pos      report.Position
	rule     string
	from, to config.Level
	// glob is "" for the files that no override is for.
	glob string
}

// weakerGlobs names each glob from the directory of the file that its line points
// to, so that configurations that extend one file name what it writes alike.
func weakerGlobs(o Options, c *config.Config, all []config.Weakening) []WeakerGlob {
	abs := func(path string) string {
		if !filepath.IsAbs(path) {
			path = filepath.Join(o.Dir, path)
		}
		return path
	}
	var out []WeakerGlob
	for _, w := range all {
		pos := placeOfLine(o, c, w.Source, w.Line)
		glob := w.Where
		if glob != "" {
			dir := filepath.FromSlash(w.In)
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(abs(c.Dir), dir)
			}
			rel, err := filepath.Rel(filepath.Dir(pos.Filename), dir)
			if err != nil {
				rel = dir
			}
			if rel != "." {
				glob = config.From(glob, filepath.ToSlash(rel))
			}
		}
		out = append(out, WeakerGlob{
			pos:  report.Position{Filename: pos.Filename, Line: pos.Line, Column: pos.Column},
			rule: w.Rule, from: w.From, to: w.To, glob: glob,
		})
	}
	return out
}

// WeakerGlobs makes one line of the globs that a line of a configuration makes a
// rule weaker for in the same way, and one of each glob that it ignores.
func WeakerGlobs(all []WeakerGlob) []report.Weaker {
	var order []WeakerGlob
	globs := map[WeakerGlob][]string{}
	for _, w := range all {
		key := w
		switch {
		case w.rule == "": // each ignored glob has a line of its own
		case w.glob != "":
			key.glob = "*" // apart from the line about all other files
		}
		if _, ok := globs[key]; !ok {
			order = append(order, key)
		}
		if !slices.Contains(globs[key], w.glob) {
			globs[key] = append(globs[key], w.glob)
		}
	}
	var out []report.Weaker
	for _, k := range order {
		w := report.Weaker{Pos: k.pos}
		list := strings.Join(globs[k], ", ")
		if k.rule == "" {
			w.Text = list + " is ignored"
		} else {
			w.Rule, w.Text = k.rule, fmt.Sprintf("%s went from %s to %s", k.rule, k.from, k.to)
			if list != "" {
				w.Text += " in " + list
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
	without, prev := map[string][]string{}, p.Was
	by := map[string]int{} // key of a weakening → the entry that it is from
	levels := map[string]config.Level{}
	for i, e := range gone {
		without[e.file] = append(without[e.file], e.name)
		c, err := config.LoadWithout(p.Was.Path, p.At, without, Presets)
		if err != nil {
			return nil, nil, err
		}
		for _, w := range c.Weaker(prev.Summary(), knownRule) {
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
		pos := placeOfLine(o, p.Now, e.now, 1)
		lines = append(lines, report.Weaker{
			Pos:  report.Position{Filename: pos.Filename, Line: pos.Line, Column: pos.Column},
			Text: e.name + " is no longer extended: " + numberOfRules(slices.Collect(maps.Values(rules[i]))),
		})
	}
	return lines, left, nil
}

// numberOfRules says how many rules went to each of the levels.
func numberOfRules(levels []config.Level) string {
	count := map[config.Level]int{}
	for _, level := range levels {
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
	return strings.Join(said, ", ")
}

// LowerLevels has, by the ID of a rule, how much lower its level is.
type LowerLevels map[string]LowerLevel

// LowerLevel is a level before a change and after it.
type LowerLevel struct{ From, To config.Level }

// Add takes over the levels of another file, of two the greater fall.
func (l LowerLevels) Add(more LowerLevels) {
	for id, level := range more {
		if had, ok := l[id]; ok {
			level = LowerLevel{max(had.From, level.From), min(had.To, level.To)}
		}
		l[id] = level
	}
}

// Text names the rules with their levels, or says how many there are when they are more
// than a few. rule is the only one, or "".
func (l LowerLevels) Text() (rule, text string) {
	const few = 3
	ids := slices.Sorted(maps.Keys(l))
	if len(ids) > few {
		var levels []config.Level
		for _, level := range l {
			levels = append(levels, level.To)
		}
		return "", numberOfRules(levels)
	}
	var said []string
	for _, id := range ids {
		said = append(said, fmt.Sprintf("%s went from %s to %s", id, l[id].From, l[id].To))
	}
	if len(ids) == 1 {
		rule = ids[0]
	}
	return rule, strings.Join(said, ", ")
}
