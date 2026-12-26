package engine

import (
	"cmp"
	"fmt"
	"go/version"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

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
	for _, part := range was.partsOf(p.Was.Dir, p.Was) {
		key := part.key(to(part.Rule))
		hashes[key] = append(hashes[key], part.Hash)
	}
	told := map[string]bool{}
	for _, part := range now.partsOf(o.Dir, p.Now) {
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

// LowerGo is the line about a go.mod whose `go` line a change lowered.
type LowerGo struct {
	report.Weaker
	// From is the version before.
	From string
	// Off is the number of rules that this turns off.
	Off int
}

// LoweredGo compares the go.mod of a module with the one that it had in the directory
// was. configs are those that apply in the module. It returns nil unless the version
// is lower.
func LoweredGo(was, module string, configs []*config.Config) *LowerGo {
	before, now := moduleFile(was), moduleFile(module)
	if before == nil || now == nil {
		return nil
	}
	from, to := goLine(before), goLine(now)
	if version.Compare("go"+to, "go"+from) >= 0 {
		return nil
	}
	// The rest of go.mod is as it is, so that only this line counts.
	raised := *now
	raised.Go = before.Go
	off := map[string]bool{}
	add := func(rules map[string]config.Rule) {
		for id, r := range rules {
			if r.Level < config.Warning {
				continue
			}
			if r.Premise != nil {
				if r.Premise.Check(&raised) == nil && r.Premise.Check(now) != nil {
					off[id] = true
				}
				continue
			}
			c, err := linters.Lookup(id)
			if err != nil || c.NeedsGo() == "" {
				continue
			}
			needs := "go" + c.NeedsGo()
			if version.Compare("go"+from, needs) >= 0 && version.Compare("go"+to, needs) < 0 {
				off[id] = true
			}
		}
	}
	for _, c := range configs {
		add(c.Rules)
		for _, o := range c.Overrides {
			add(o.Rules)
		}
	}
	line := 1
	if now.Go != nil {
		line = now.Go.Syntax.Start.Line
	}
	rules := fmt.Sprintf("%d rules are off", len(off))
	if len(off) == 1 {
		rules = "1 rule is off"
	}
	return &LowerGo{
		Weaker: report.Weaker{
			Pos:  report.Position{Filename: filepath.Join(module, "go.mod"), Line: line, Column: 1},
			Text: fmt.Sprintf("go went from %s to %s: %s", from, to, rules),
		},
		From: from, Off: len(off),
	}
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
