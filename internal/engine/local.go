package engine

import (
	"cmp"
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/pattern"
)

// localRules are the repository's rules that each configuration sees, by
// name. Two configurations can see different rules under one ID.
type localRules struct {
	byConfig map[*config.Config]map[string]*linters.Check
	// patterns are the rules behind the checks of pattern rules.
	patterns map[*linters.Check]*pattern.Rule
}

// registerLocal registers the rules visible from the configurations as the
// checks of the linters called "local". A rule that fails to load is a
// configuration error, never skipped: a rule that silently does not run
// looks like a clean result. built returns the directories of the Go rules this
// golyze carries for a configuration.
func registerLocal(configs []*config.Config, built func(*config.Config) []string) (*localRules, error) {
	rules, patterns := map[*config.Config]map[string]*linters.Check{}, map[*linters.Check]*pattern.Rule{}
	var dirs []string
	byDir := map[string][]*linters.Check{}
	byFile := map[string]*linters.Check{}
	values := map[*linters.Check]map[string]any{}
	for _, c := range configs {
		visible, err := pattern.Load(c.RuleDirs)
		if err != nil {
			return nil, err
		}
		rules[c] = map[string]*linters.Check{}
		for _, r := range visible {
			chk := byFile[r.File]
			if chk == nil {
				def, err := r.Resolve(nil)
				if err != nil {
					return nil, err
				}
				chk = &linters.Check{
					Name:        r.Name,
					Analyzer:    r.Analyzer(func() map[string]any { return def }),
					FindsByName: r.FindsByName(),
					Doc:         r.Message,
					Hint:        r.Hint,
					Fixable:     r.Fixable(),
					FixSafe:     r.FixSafe,
					// A pattern rule sees syntax and types only.
					IgnoresGoMod: true,
				}
				byFile[r.File], values[chk], patterns[chk] = chk, def, r
				dir := filepath.Dir(r.File)
				if byDir[dir] == nil {
					dirs = append(dirs, dir)
				}
				byDir[dir] = append(byDir[dir], chk)
			}
			rules[c][r.Name] = chk
		}
	}
	var all []*linters.Linter
	for _, dir := range dirs {
		checks := byDir[dir]
		l := localLinter(checks)
		l.Declare = func() map[string][]linters.Option {
			out := map[string][]linters.Option{}
			for _, chk := range checks {
				out[chk.Name] = patternOptions(patterns[chk], values[chk])
			}
			return out
		}
		all = append(all, l)
	}
	var goChecks []*linters.Check
	for _, a := range GoRules {
		goChecks = append(goChecks, &linters.Check{Name: a.Name, Analyzer: a, FindsByName: len(GoRulesHeld) > 0, IgnoresGoMod: len(GoRulesHeld) == 0, Fixable: true})
	}
	for _, c := range configs {
		for i, chk := range goChecks {
			if !seesGoRule(c, built(c), i) {
				continue
			}
			if rules[c][chk.Name] != nil {
				return nil, fmt.Errorf("rule local/%s is defined twice (a pattern rule or another Go rule has the name)", chk.Name)
			}
			rules[c][chk.Name] = chk
		}
	}
	// Also without a Go rule, so that there always is a linter called local.
	l := localLinter(goChecks)
	l.Declare = func() map[string][]linters.Option {
		out := map[string][]linters.Option{}
		for _, chk := range goChecks {
			out[chk.Name] = goRuleOptions(chk.Analyzer)
		}
		return out
	}
	all = append(all, l)
	// The Go rules are the same analyzers in every run, so an earlier run's
	// options must be gone before Declare takes their flags as the defaults.
	for _, old := range linters.Named("local") {
		if err := old.Configure(nil); err != nil {
			return nil, err
		}
	}
	linters.Replace("local", all...)
	return &localRules{byConfig: rules, patterns: patterns}, nil
}

func localLinter(checks []*linters.Check) *linters.Linter {
	return &linters.Linter{Name: "local", Checks: checks, Independent: true, Message: func(_ *linters.Check, msg string) string { return msg }}
}

// seesGoRule reports whether GoRules[i], built from the directories built, is
// visible from c.
func seesGoRule(c *config.Config, built []string, i int) bool {
	if len(GoRuleCounts) == 0 {
		return true
	}
	for m, n := range GoRuleCounts {
		if i < n {
			return m < len(built) && slices.Contains(c.RuleDirs, built[m])
		}
		i -= n
	}
	return false
}

// lookup finds the check that a rule ID means under a configuration. Nil with
// no error is a local ID that may name a Go rule this golyze was not built
// with: the names are known only by building the rules.
func (r *localRules) lookup(c *config.Config, id string, unbuilt bool) (*linters.Check, error) {
	name, local := strings.CutPrefix(id, "local/")
	if !local {
		chk, err := linters.Lookup(id)
		if err != nil {
			return nil, fmt.Errorf("%s%s", err, r.suggest(c, id))
		}
		return chk, nil
	}
	switch chk := r.byConfig[c][name]; {
	case chk != nil:
		return chk, nil
	case unbuilt:
		return nil, nil
	}
	return nil, fmt.Errorf("unknown rule %q%s", id, r.suggest(c, id))
}

// elsewhere says which other configuration has a local rule that is unknown
// under c. What lookup says is stored with the findings of a package, which
// depend on its own configuration only.
func (r *localRules) elsewhere(c *config.Config, id string) string {
	name, local := strings.CutPrefix(id, "local/")
	if !local || r.byConfig[c][name] != nil {
		return ""
	}
	for _, other := range slices.SortedFunc(maps.Keys(r.byConfig), func(a, b *config.Config) int { return cmp.Compare(a.Path, b.Path) }) {
		if r.byConfig[other][name] != nil {
			return fmt.Sprintf("; it belongs to %s: extend that file to use it", other.Path)
		}
	}
	return ""
}

// suggest names the rule ID nearest to id under a configuration.
func (r *localRules) suggest(c *config.Config, id string) string {
	return suggest(id, func(chk *linters.Check) bool { return chk.Linter.Name != "local" || r.byConfig[c][chk.Name] == chk })
}

// patternOptions declares the options of a pattern rule, whose analyzer reads
// them from values.
func patternOptions(r *pattern.Rule, values map[string]any) []linters.Option {
	var out []linters.Option
	for _, name := range slices.Sorted(maps.Keys(r.Options)) {
		o := r.Options[name]
		out = append(out, linters.Option{
			Name: name, Type: linters.OptionType(o.Type), Default: o.Default,
			Set: func(v any) error {
				cv, err := o.Convert(v)
				if err == nil {
					values[name] = cv
				}
				return err
			},
			Reset: func() { values[name] = o.Default },
		})
	}
	return out
}

// goRuleOptions declares the flags of a Go rule's analyzer as its options.
func goRuleOptions(a *analysis.Analyzer) []linters.Option {
	var out []linters.Option
	a.Flags.VisitAll(func(f *flag.Flag) {
		o := linters.FlagOption(f.Name, &a.Flags, f.Name)
		o.Set = func(v any) error { return a.Flags.Set(f.Name, fmt.Sprint(v)) }
		// The analyzer may read its flags once and keep what it made of them.
		o.Uniform = true
		out = append(out, o)
	})
	return out
}
