package engine

import (
	"cmp"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"reflect"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// localRules are the repository's rules that each configuration sees, by
// name. Two configurations can see different rules under one ID.
type localRules struct {
	byConfig map[*config.Config]map[string]*linters.Check
	// shared lists the built-in checks that have the analyzer of a Go rule,
	// by the check of the Go rule. The two read options from the same
	// variables.
	shared map[*linters.Check][]*linters.Check
}

// registerLocal registers the rules visible from the configurations as the
// checks of the linters called "local". A rule that fails to load is a
// configuration error, never skipped: a rule that silently does not run
// looks like a clean result. built returns the directories of the Go rules this
// golyze carries for a configuration.
func registerLocal(configs []*config.Config, built func(*config.Config) []string) (*localRules, error) {
	rules := map[*config.Config]map[string]*linters.Check{}
	for _, c := range configs {
		if err := CheckRuleDirs(c.RuleDirs); err != nil {
			return nil, err
		}
		rules[c] = map[string]*linters.Check{}
	}
	var all []*linters.Linter
	var goChecks []*linters.Check
	for _, a := range GoRules {
		leaveImports(a, definedBy(a))
		goChecks = append(goChecks, &linters.Check{Name: a.Name, Analyzer: a, FindsByName: len(GoRulesHeld) > 0, IgnoresGoMod: len(GoRulesHeld) == 0 && !GoRulesFollow.Files, Fixable: true})
	}
	for _, c := range configs {
		for i, chk := range goChecks {
			if !seesGoRule(c, built(c), i) {
				continue
			}
			if other := rules[c][chk.Name]; other != nil {
				return nil, definedTwice(built(c), slices.Index(goChecks, other), i)
			}
			rules[c][chk.Name] = chk
		}
	}
	shared := sharedChecks(goChecks)
	// A Go rule that shares its analyzer is a linter of its own, so that
	// configuring it leaves the flags of the other Go rules alone. Also
	// without a Go rule, there is always a linter called local.
	var together []*linters.Check
	for _, chk := range goChecks {
		if shared[chk] == nil {
			together = append(together, chk)
		} else {
			all = append(all, goRuleLinter([]*linters.Check{chk}))
		}
	}
	all = append(all, goRuleLinter(together))
	// The Go rules are the same analyzers in every run, so an earlier run's
	// options must be gone before Declare takes their flags as the defaults.
	// So must those of the built-in rules that share them.
	restore := linters.Named("local")
	for _, builtins := range shared {
		for _, b := range builtins {
			b.Options()
			restore = append(restore, b.Linter)
		}
	}
	for _, old := range restore {
		if err := old.Configure(nil); err != nil {
			return nil, err
		}
	}
	linters.Replace("local", all...)
	// Before any linter sets a flag that they share.
	for chk := range shared {
		chk.Options()
	}
	return &localRules{byConfig: rules, shared: shared}, nil
}

// sharedChecks finds the built-in checks that run the analyzer of a Go rule.
func sharedChecks(goChecks []*linters.Check) map[*linters.Check][]*linters.Check {
	out := map[*linters.Check][]*linters.Check{}
	for _, l := range linters.All() {
		if l.Name == "local" {
			continue
		}
		for _, b := range l.Checks {
			for _, chk := range goChecks {
				if chk.Analyzer == b.Analyzer {
					out[chk] = append(out[chk], b)
				}
			}
		}
	}
	return out
}

func goRuleLinter(checks []*linters.Check) *linters.Linter {
	l := &linters.Linter{Name: "local", Checks: checks, Independent: true, Message: func(_ *linters.Check, msg string) string { return msg }}
	l.Declare = func() map[string][]linters.Option {
		out := map[string][]linters.Option{}
		for _, chk := range checks {
			out[chk.Name] = goRuleOptions(chk.Analyzer)
		}
		return out
	}
	return l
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

// goRuleHome returns the directory that GoRules[i] is from, of the directories that
// this golyze was built with.
func goRuleHome(built []string, i int) string {
	for m, n := range GoRuleCounts {
		if i < n && m < len(built) {
			return built[m]
		}
		i -= n
	}
	return "this golyze"
}

// definedTwice is the error about GoRules[i] and GoRules[j], which have one name and
// are seen together.
func definedTwice(built []string, i, j int) error {
	name, home, other := GoRules[i].Name, goRuleHome(built, i), goRuleHome(built, j)
	if home != other {
		return fmt.Errorf("rule local/%s is defined twice, in %s and in %s: give one of them another name", name, home, other)
	}
	from, otherFrom := definedBy(GoRules[i]), definedBy(GoRules[j])
	if from == otherFrom {
		return fmt.Errorf("rule local/%s is twice in the Analyzers of %s: take one out, or give it another name", name, home)
	}
	return fmt.Errorf("rule local/%s is defined twice in the Analyzers of %s, by %s and by %s: take one out, or give it another name", name, home, from, otherFrom)
}

// definedBy names the package of the function that an analyzer runs, with the version
// of its module when that is a dependency.
func definedBy(a *analysis.Analyzer) string {
	f := runtime.FuncForPC(reflect.ValueOf(a.Run).Pointer())
	if f == nil {
		return "an unknown package"
	}
	dir, last := path.Split(f.Name())
	last, _, _ = strings.Cut(last, ".")
	pkg, err := url.PathUnescape(dir + last) // the linker escapes a dot in the last element
	if err != nil {
		return "an unknown package"
	}
	info, _ := debug.ReadBuildInfo()
	if info == nil {
		return pkg
	}
	var of *debug.Module
	for _, m := range info.Deps {
		if (pkg == m.Path || strings.HasPrefix(pkg, m.Path+"/")) && (of == nil || len(m.Path) > len(of.Path)) {
			of = m
		}
	}
	switch {
	case of == nil || of.Version == "" || of.Version == "(devel)":
		return pkg
	case of.Path == pkg:
		return pkg + "@" + of.Version
	}
	return fmt.Sprintf("%s (%s@%s)", pkg, of.Path, of.Version)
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
	if dir := withoutGoMod(c.RuleDirs); dir != "" {
		return nil, fmt.Errorf("unknown rule %q: the Go files in %s are not used, since it has no go.mod; run `go mod init <path>` and `go mod tidy` there", id, dir)
	}
	return nil, fmt.Errorf("unknown rule %q%s", id, r.suggest(c, id))
}

// withoutGoMod returns the first of the rule directories that has Go files and no
// go.mod, or "".
func withoutGoMod(dirs []string) string {
	i := slices.IndexFunc(dirs, func(dir string) bool {
		files, _ := fs.Glob(os.DirFS(dir), "*.go")
		return len(files) > 0 && !load.IsModuleRoot(dir)
	})
	if i < 0 {
		return ""
	}
	return dirs[i]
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

// goRuleOptions declares the flags of a Go rule's analyzer as its options.
func goRuleOptions(a *analysis.Analyzer) []linters.Option {
	var out []linters.Option
	a.Flags.VisitAll(func(f *flag.Flag) {
		o := linters.FlagOption(f.Name, &a.Flags, f.Name)
		o.Set = func(v any) error {
			text, err := goRuleFlagText(v)
			if err != nil {
				return err
			}
			return a.Flags.Set(f.Name, text)
		}
		o.Usage = f.Usage
		// The analyzer may read its flags once and keep what it made of them.
		o.Uniform = true
		out = append(out, o)
	})
	return out
}

// leaveImports turns off, by default, the finding of perfsprint about the imports that
// its fixes need or leave unused. It is no finding about the code, and its fix meets
// golyze's own change of the imports, which every fix gets. from is definedBy(a).
func leaveImports(a *analysis.Analyzer, from string) {
	f := a.Flags.Lookup("fiximports")
	if f == nil || f.DefValue != "true" || !strings.HasPrefix(from, "github.com/catenacyber/perfsprint/") {
		return
	}
	if a.Flags.Set(f.Name, "false") == nil {
		f.DefValue = "false"
	}
}

// goRuleFlagText is the text of an option value for a flag of a Go rule. Only
// the rule knows how its flag reads a list, so golyze does not join one with
// commas, as it does for the built-in rules.
func goRuleFlagText(v any) (string, error) {
	var got string
	switch v.(type) {
	case nil:
		got = "null"
	case []any:
		got = "a list"
	case map[string]any, map[any]any:
		got = "a map"
	default:
		return fmt.Sprint(v), nil
	}
	return "", fmt.Errorf("want a string, a number or a boolean, not %s", got)
}
