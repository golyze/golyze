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
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
)

// Place is where a value of the configuration is written.
type Place struct {
	Source string // a configuration file or a preset; "" for no place
	Line   int    // 0 for a preset
	// Extended: the file is one that the configuration extends.
	Extended bool
	// Overrides are the globs of the override the value is in.
	Overrides []string
}

// ShownRule is one rule as a run applies it to a file.
type ShownRule struct {
	ID    string
	Level config.Level
	// Place is empty for a rule that is always on.
	Place   Place
	Options []ShownOption
	// Fix is what the entry says about the fixes of the rule, or "".
	Fix string
	// Premised is judged by the module of the file.
	Premised
	// DefinedIn is the file of a pattern rule or the directory of the Go
	// rule module; empty for a built-in rule.
	DefinedIn string
	// Unchecked: the ID may name a Go rule, which only a build with the Go
	// rules tells, and none is enabled.
	Unchecked bool
}

// ShownOption is an option at another value than its default.
type ShownOption struct {
	Name  string
	Value any
	Place Place
}

// Shown is the configuration in effect for one file.
type Shown struct {
	// NotLinted says why a run reports nothing on the file; Rules is then
	// empty.
	NotLinted string
	// Note says when a run does not report on the file although Rules apply.
	Note  string
	Rules []ShownRule
}

// Show resolves what a run from dir with this configuration applies to file,
// a Go file or a go.mod, which must exist. Like a run, it rejects a mistake
// anywhere in the configuration.
func Show(dir string, c *config.Config, file string) (*Shown, error) {
	options, err := configureOne(c)
	if err != nil {
		return nil, err
	}
	file = listedPath(dir, file)
	out := &Shown{}
	if out.NotLinted, err = notLinted(dir, c, file); err != nil {
		return out, err
	}
	goMod := filepath.Base(file) == "go.mod"
	// Apart from the rest: a run judges these by the module, so that neither
	// overrides nor `ignores` reach them.
	var ofModule []ShownRule
	var on []string
	if goMod && !ruleFile(file) {
		if ofModule, err = moduleRules(c, filepath.Dir(file)); err != nil {
			return nil, err
		}
		for _, r := range ofModule {
			if r.Level != config.Off {
				on = append(on, r.ID)
			}
		}
	}
	if out.NotLinted != "" {
		if len(on) > 0 {
			out.Note = out.NotLinted + " for every rule but " + strings.Join(on, " and ")
			out.NotLinted, out.Rules = "", ofModule
		}
		return out, nil
	}
	if goMod {
		out.Note = "a run reports on go.mod when it lints a package of the module, not when it names only files"
		if len(on) > 0 {
			out.Note += "; this does not hold for " + strings.Join(on, " and ")
		}
		out.Rules = ofModule
	} else {
		out.Note = skippedDir(dir, file)
	}
	defined, err := definitions(c)
	if err != nil {
		return nil, &ConfigError{err}
	}
	here, set := placeIn(c, file), map[*linters.Linter]checkOptions{}
	for _, id := range c.IDs() {
		r, override := c.RuleFor(id, file)
		// Without an override, a rule that is off and has no file is one that no
		// entry applies to here.
		if r.Level == config.Off && override == nil && (r.Source == "" || strings.HasPrefix(r.Source, "golyze:")) {
			continue
		}
		chk, err := options.find(c, id)
		if err != nil {
			return nil, &ConfigError{err}
		}
		if goMod && (isModuleRule(id) || !reportsInGoMod(chk)) {
			continue
		}
		s := ShownRule{ID: id, Level: r.Level, Place: placeOf(c, r, override), DefinedIn: defined[id], Fix: r.Fix, Unchecked: chk == nil && defined[id] == ""}
		if chk != nil && r.Level != config.Off {
			opts, ok := set[chk.Linter]
			if !ok {
				opts = options.in(chk.Linter, here)
				set[chk.Linter] = opts
			}
			for _, o := range chk.Linter.Changed(opts, chk.Name) {
				from, by, _ := c.OptionsIn(chk.Linter.Name+"/"+o.From, here.overrides)
				s.Options = append(s.Options, ShownOption{Name: o.Name, Value: from.Options[o.Key], Place: placeOf(c, from, by)})
			}
		}
		if chk != nil {
			s.Premised = premisedIn(premiseOf(c, chk, options.local.patterns[chk]), filepath.Dir(file))
		}
		out.Rules = append(out.Rules, s)
	}
	for _, l := range linters.All() {
		for _, chk := range l.Checks {
			// The one that is always on reads comments of Go files.
			if chk.AlwaysOn && !goMod {
				out.Rules = append(out.Rules, ShownRule{ID: chk.ID(), Level: config.Error})
			}
		}
	}
	slices.SortFunc(out.Rules, func(a, b ShownRule) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}

// reportsInGoMod says whether a run can report a finding of chk in a go.mod,
// the rules of moduleRules aside. A nil chk is a name that may be of a Go rule.
func reportsInGoMod(chk *linters.Check) bool {
	return chk == nil || chk.GoMod || isGoRule(chk)
}

func isModuleRule(id string) bool {
	return id == linters.MissingBaseline || id == linters.WeakenedConfig
}

// moduleRules returns golyze/missing-baseline and golyze/weakened-config as a
// run applies them to the module in dir: at the level of the entry under
// `rules`, or at a higher one that a record has.
func moduleRules(c *config.Config, dir string) ([]ShownRule, error) {
	record, err := baseline.LoadLevels(dir)
	if err == nil {
		err = record.LookAround(nil)
	}
	if err != nil {
		return nil, err
	}
	around, aroundDir := record.LevelAround(linters.MissingBaseline)
	var out []ShownRule
	for _, m := range []struct {
		id       string
		recorded config.Level
		by       string
	}{
		{linters.MissingBaseline, around, aroundDir},
		{linters.WeakenedConfig, record.HighestLevelOf(linters.WeakenedConfig), dir},
	} {
		r := c.Rules[m.id]
		s := ShownRule{ID: m.id, Level: r.Level, Place: placeOf(c, r, nil)}
		if m.recorded > r.Level {
			s.Level, s.Place = m.recorded, Place{Source: filepath.Join(m.by, ".golyze")}
		}
		// Off is listed only when a file says so.
		if s.Level != config.Off || r.Source != "" && !strings.HasPrefix(r.Source, "golyze:") {
			out = append(out, s)
		}
	}
	return out, nil
}

// listedPath is file as go lists it from dir, which is what a run matches
// globs against: the argument can reach it through other symbolic links, or
// name it in another case where the file system ignores case.
func listedPath(dir, file string) string {
	if p := dirPattern(dir, filepath.Dir(file)); !filepath.IsAbs(p) {
		file = filepath.Join(dir, p, filepath.Base(file))
	}
	info, err := os.Stat(file)
	entries, readErr := os.ReadDir(filepath.Dir(file))
	if err != nil || readErr != nil || slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == filepath.Base(file) }) {
		return file
	}
	for _, e := range entries {
		if name := filepath.Join(filepath.Dir(file), e.Name()); sameFile(name, info) {
			return name
		}
	}
	return file
}

// definitions maps the ID of each rule that a configuration sees in the
// repository to where it is defined. The names of Go rules are known only to a golyze built with them.
func definitions(c *config.Config) (map[string]string, error) {
	rules, err := pattern.Load(c.RuleDirs)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, r := range rules {
		out["local/"+r.Name] = r.File
	}
	next := 0
	for i, n := range GoRuleCounts {
		for _, a := range GoRules[next : next+n] {
			if i < len(GoRuleModules) && slices.Contains(c.RuleDirs, GoRuleModules[i]) {
				out["local/"+a.Name] = GoRuleModules[i]
			}
		}
		next += n
	}
	return out, nil
}

func placeOf(c *config.Config, r config.Rule, o *config.Override) Place {
	p := Place{Source: r.Source, Line: r.Line, Extended: r.Source != "" && !strings.HasPrefix(r.Source, "golyze:") && r.Source != c.Path}
	if o != nil {
		for _, g := range o.Files {
			p.Overrides = append(p.Overrides, g.Pattern)
		}
	}
	return p
}

// globPlace names a glob of ignores and where it is written, seen from dir.
func globPlace(dir string, g config.Glob) string {
	path := g.Source
	if r, err := filepath.Rel(dir, path); err == nil {
		path = filepath.ToSlash(r)
	}
	return fmt.Sprintf("%q (%s:%d)", g.Pattern, path, g.Line)
}

// notLinted says why a run that names file reports nothing on it, or "".
func notLinted(dir string, c *config.Config, file string) (string, error) {
	// Not in skipReason: a run that names go.mod still says it is no Go file.
	if filepath.Base(file) == "go.mod" {
		switch {
		case ruleFile(file):
			return "it is part of a rule under .golyze/rules", nil
		case c.Ignored(file):
			g, _ := c.IgnoredBy(file)
			return "ignores " + globPlace(dir, g), nil
		}
		return "", nil
	}
	if reason, err := skipReason(dir, config.Every(c), file); err != nil || reason != "" {
		return reason, err
	}
	excluded, problem, err := load.FileStatus(load.Options{Dir: dir, Patterns: []string{dirPattern(dir, filepath.Dir(file))}, Tags: c.Tags}, filepath.Base(file))
	switch {
	case err != nil:
		return "", err
	case excluded:
		return "the build leaves it out, by a build constraint or its file name", nil
	case problem != "":
		return "go does not build it: " + problem, nil
	}
	return "", nil
}

// skippedDir says which directory above file keeps it out of patterns such
// as ./..., or "". go skips names only below a module's root, and only below
// the directory such a pattern starts in.
func skippedDir(dir, file string) string {
	const lints = "a run lints it when it names the file or its package"
	root := load.ModuleRoot(filepath.Dir(file))
	if root == "" {
		return ""
	}
	var below []string
	for d := filepath.Dir(file); d != root && !sameDir(d, dir); d = filepath.Dir(d) {
		below = append(below, filepath.Base(d))
	}
	for _, name := range slices.Backward(below) {
		if load.SkippedDir(name) {
			return fmt.Sprintf("it is under %s/, which patterns such as ./... skip; %s", name, lints)
		}
	}
	if load.IgnoredByGoMod(root, filepath.Dir(file)) {
		return "an ignore directive of go.mod keeps it out of patterns such as ./...; " + lints
	}
	return ""
}
