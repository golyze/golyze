package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// errorRules describes the rules about errors in the linted code, which are
// no checks.
var errorRules = map[string]string{
	syntaxRule:    "Report a syntax error in the linted code.",
	typecheckRule: "Report a type error in the linted code.",
}

const (
	errorRuleDescription = "Fix the code: golyze cannot lint what does not compile. No comment suppresses it."
	recommended          = config.Recommended
)

// Explanation is what golyze knows about one rule, or the rules of one linter.
type Explanation struct {
	// Rules lists the rules of a linter; the other fields are then empty.
	Rules []ExplainedRule

	ID, Summary, Description, URL string
	Options                       []linters.Option
	// Example is nil for a rule without one.
	Example *linters.Example
	// Settable: .golyze.yaml can set the rule's level.
	Settable bool
	// Recommended is the level in golyze:recommended, which holds no rule of
	// the repository.
	Recommended *config.Level
	// Modern: the rule is in golyze:modern.
	Modern bool
	// NotInTests: golyze:recommended leaves the rule out of test files.
	NotInTests bool
	// Style: golyze rule demote can lower the rule.
	Style bool
	Level config.Level
	// Place is where the configuration sets Level; empty when nothing does.
	Place Place
	// Premised is judged by the module of the current directory, as Level is
	// the level there.
	Premised
	// Overrides lists the entries of overrides that set the rule, when one of
	// them changes its level.
	Overrides []ExplainedOverride
	DefinedIn string
	// Opens says where a Go rule can open files by itself, which go test does not
	// let an analyzer of a go.vet file do.
	Opens []string
}

// ExplainedRule is one rule in the list of a linter's.
type ExplainedRule struct {
	ID, Doc string
	// Recommended: the rule is in golyze:recommended.
	Recommended bool
	// Modern: it is in golyze:modern.
	Modern bool
}

// ExplainedOverride is one entry of overrides that sets the rule.
type ExplainedOverride struct {
	Level config.Level
	// Place has the globs in Overrides.
	Place Place
}

// ExplainGoRuleDirs returns the rule directories to build golyze with before
// it can explain name: it names a rule of the repository, enabled or not. There are none when
// this golyze has the rules.
func ExplainGoRuleDirs(c *config.Config, name string) ([]string, error) {
	if !unbuiltGoRules(c, GoRuleModules) || name != "local" && !strings.HasPrefix(name, "local/") {
		return nil, nil
	}
	if err := CheckRuleDirs(c.RuleDirs); err != nil {
		return nil, &ConfigError{err}
	}
	return GoModules(c.RuleDirs), nil
}

// Explain describes a rule, or lists the rules of a linter, as a run from dir
// with this configuration knows them. It does not check the rest of the configuration.
// An unknown name is a ConfigError.
func Explain(dir string, c *config.Config, name string) (*Explanation, error) {
	linterName, _, isRule := strings.Cut(name, "/")
	// The repository's rules are loaded only for a name that may be one of
	// theirs or a mistake, so that a broken one does not hide the rest.
	if linterName == "local" || linters.Get(linterName) == nil {
		if _, err := registerLocal([]*config.Config{c}, builtHere); err != nil {
			return nil, &ConfigError{err}
		}
	}
	if !isRule {
		return explainLinter(name)
	}
	presets, err := Presets(recommended)
	if err != nil {
		return nil, err
	}
	out := &Explanation{ID: name}
	if summary, ok := errorRules[name]; ok {
		out.Summary, out.Description, out.Level = summary, errorRuleDescription, config.Error
		return out, nil
	}
	chk, err := linters.Lookup(name)
	if err != nil {
		return nil, &ConfigError{fmt.Errorf("%s%s", err, suggest(name, func(*linters.Check) bool { return true }, syntaxRule, typecheckRule))}
	}
	out.Summary, out.Description, _ = strings.Cut(strings.TrimSpace(chk.Doc), "\n")
	out.URL, out.Options = chk.Analyzer.URL, slices.Clone(chk.Options())
	slices.SortFunc(out.Options, func(a, b linters.Option) int { return cmp.Compare(a.Name, b.Name) })
	if chk.Linter.Name == "local" {
		if err := explainLocal(dir, c, chk, out); err != nil {
			return nil, &ConfigError{err}
		}
	} else {
		// The analyzer's own text, unless the summary is all of it.
		if full := strings.TrimSpace(chk.Analyzer.Doc); full != strings.TrimSpace(chk.Doc) {
			if first, rest, _ := strings.Cut(full, "\n"); first == out.Summary {
				out.Description = rest
			} else {
				out.Description = full
			}
		}
		out.Example = chk.Example()
		if !chk.AlwaysOn {
			level := presets[name].Level
			out.Recommended, out.NotInTests = &level, presets[name].NotInTests
			out.Modern = chk.Modern()
		}
	}
	if chk.AlwaysOn {
		out.Level = config.Error
		return out, nil
	}
	out.Settable = true
	out.Style = out.Style || chk.Style
	rule := c.Rules[name]
	out.Level, out.Place = rule.Level, placeOf(c, rule, nil)
	differs := false
	for i := range c.Overrides {
		o := &c.Overrides[i]
		if r, ok := o.Rules[name]; ok {
			differs = differs || r.Level != rule.Level
			out.Overrides = append(out.Overrides, ExplainedOverride{Level: r.Level, Place: placeOf(c, r, o)})
		}
	}
	if !differs {
		out.Overrides = nil
	}
	return out, nil
}

// explainLocal fills in what only a rule of the repository has.
func explainLocal(dir string, c *config.Config, chk *linters.Check, out *Explanation) error {
	defined, err := definitions(c)
	if err != nil {
		return err
	}
	out.DefinedIn = defined[chk.ID()]
	out.Style = marked(c, chk.ID())
	out.Opens = GoRulesOpening[slices.Index(GoRules, chk.Analyzer)]
	out.Premised = premisedIn(premiseOf(c, chk), dir)
	out.Summary, out.Description, _ = strings.Cut(strings.TrimSpace(chk.Analyzer.Doc), "\n")
	return nil
}

func explainLinter(name string) (*Explanation, error) {
	ls := linters.Named(name)
	var checks []*linters.Check
	for _, l := range ls {
		checks = append(checks, l.Checks...)
	}
	if len(ls) > 0 && len(checks) == 0 {
		return nil, &ConfigError{fmt.Errorf("there are no rules in %q", name)}
	}
	if len(ls) == 0 {
		var names []string
		for _, l := range linters.All() {
			names = append(names, l.Name)
		}
		var ids []string
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				ids = append(ids, c.ID())
			}
		}
		return nil, &ConfigError{fmt.Errorf("unknown rule or linter %q%s", name, cmp.Or(byCheck(name, ids), nearest(name, names)))}
	}
	out := &Explanation{}
	for _, c := range checks {
		// Each further line would pass for a rule in the list.
		doc, _, _ := strings.Cut(strings.TrimSpace(c.Doc), "\n")
		out.Rules = append(out.Rules, ExplainedRule{ID: c.ID(), Doc: doc, Recommended: c.Recommended(), Modern: c.Modern()})
	}
	if name == "golyze" {
		for id, doc := range errorRules {
			out.Rules = append(out.Rules, ExplainedRule{ID: id, Doc: doc})
		}
	}
	slices.SortStableFunc(out.Rules, func(a, b ExplainedRule) int { return cmp.Compare(a.ID, b.ID) })
	return out, nil
}
