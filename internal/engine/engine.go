// Package engine runs one lint: load, type-check, analyze, report.
package engine

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/scanner"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/gcexportdata"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/pattern"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/stdfacts"
)

// Options for one run.
type Options struct {
	Dir      string
	Patterns []string
	Config   *config.Config
	Procs    int
	// Log receives phase timings when non-nil.
	Log io.Writer
	// Warn receives, during the run, what a user should know before it
	// ends, such as a rule that has not returned for long; nil is quiet.
	Warn io.Writer
	// Timing records time per analyzer (costs a little).
	Timing bool
	// Labels tags CPU profile samples with the analyzer's name.
	Labels bool
	// CacheDir holds results between runs; empty runs without a cache.
	CacheDir string
	// Disregard names the readers of other tools' suppression comments, of
	// suppress.Readers, that report what the comments hide.
	Disregard []string
	// Compare makes a result that can be compared with another run's: every
	// finding, since the one shown for a line can hide others, and Files.
	Compare bool
	// ExamplesHold tells that a run with this configuration has checked the
	// examples of its pattern rules.
	ExamplesHold bool
}

// Result of one run.
type Result struct {
	Issues []report.Issue
	// Errors are failures that stop analysis of some package: type errors
	// in linted code are reported as issues instead.
	Errors []error
	// All are the issues before one per line is kept. A package that is
	// checked with and without its tests can repeat them. All and Build are
	// empty when nothing changed since the last run, which cannot happen with
	// an unsaved configuration.
	All   []report.Issue
	Build Build
	// Files are the files the run depended on outside the module cache and
	// the standard library, set only with Options.Compare. Some may not
	// exist.
	Files []string
	// Untyped are the files, of a run with Compare, of the packages that did
	// not parse or type-check, where findings can be missing.
	Untyped []string
}

// Build is what a run linted.
type Build struct {
	GOOS, GOARCH string
	Modules      []string // the paths of the main modules
}

// ConfigError is a problem in the configuration (exit code 2).
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }

// Presets resolves golyze's built-in presets.
func Presets(name string) (map[string]config.Rule, error) {
	rest, ok := strings.CutPrefix(name, "golyze:")
	if !ok {
		return nil, fmt.Errorf("unknown preset %q", name)
	}
	out := map[string]config.Rule{}
	add := func(l *linters.Linter, all bool) {
		for _, c := range l.Checks {
			if (all || c.Default) && !c.AlwaysOn {
				out[c.ID()] = config.Rule{Level: config.Error, Source: name}
			}
		}
	}
	if rest == "recommended" {
		for _, l := range linters.All() {
			if l.Recommended {
				add(l, false)
			}
		}
		return out, nil
	}
	ln, all := strings.CutSuffix(rest, "/all")
	l := linters.Get(ln)
	if l == nil {
		var hint string
		if c := linters.Canonical(ln); c != ln {
			hint = fmt.Sprintf(" (did you mean golyze:%s%s?)", c, strings.TrimPrefix(rest, ln))
		}
		return nil, fmt.Errorf("unknown preset %q%s", name, hint)
	}
	add(l, all)
	return out, nil
}

// Checks resolves the enabled rules of a configuration and applies their
// options to the linters. An unknown rule ID is an error at every level.
func Checks(c *config.Config) ([]*linters.Check, error) {
	f, err := configure(c)
	if err != nil {
		return nil, err
	}
	return f.checks, nil
}

// configure is Checks that also returns the options of the rules.
func configure(c *config.Config) (*fileOptions, error) {
	if err := registerLocal(c); err != nil {
		return nil, &ConfigError{err}
	}
	var checks []*linters.Check
	enabled := c.Enabled()
	for _, id := range c.IDs() {
		chk, err := lookupRule(c, id)
		if err != nil {
			return nil, &ConfigError{err}
		}
		if chk != nil && chk.AlwaysOn {
			return nil, &ConfigError{fmt.Errorf("%s cannot be set: it is always an error", id)}
		}
		if _, on := slices.BinarySearch(enabled, id); !on {
			continue
		}
		if chk == nil {
			// GoRuleDirs sends such a configuration to a golyze built with
			// the Go rules, so this one was not.
			return nil, &ConfigError{fmt.Errorf("unknown rule %q%s", id, suggest(id))}
		}
		checks = append(checks, chk)
	}
	f, err := configureLinters(c, checks)
	if err != nil {
		return nil, &ConfigError{err}
	}
	return f, nil
}

// resolvePaths returns the options with the check's path options resolved
// against dir.
func resolvePaths(chk *linters.Check, opts map[string]any, dir string) map[string]any {
	if dir == "" {
		return opts
	}
	out := maps.Clone(opts)
	for k, v := range opts {
		s, ok := v.(string)
		if o, known := chk.Option(k); !ok || !known || !o.Path {
			continue
		}
		parts := strings.Split(s, ",")
		for i, p := range parts {
			// go-critic trims each element too.
			if p = strings.TrimSpace(p); p != "" && !filepath.IsAbs(p) {
				p = filepath.Join(dir, p)
			}
			parts[i] = p
		}
		out[k] = strings.Join(parts, ",")
	}
	return out
}

// GoRules are the analyzers of the repository's Go rules, set in a golyze
// built with them (see golyzemain).
var GoRules []*analysis.Analyzer

// GoRuleCounts is the number of GoRules of each Go rule module, in the order
// GoRuleDirs returned their directories.
var GoRuleCounts []int

// GoRulesHeld says why the source of GoRules does not show that their
// findings depend only on what the cutoffs know (see package rulescan).
// Empty, the Go rules take part in both cutoffs.
var GoRulesHeld []string

// goRuleHeld reports whether a Go rule is among checks and GoRulesHeld
// applies to it.
func goRuleHeld(checks []*linters.Check) bool {
	return len(GoRulesHeld) > 0 && slices.ContainsFunc(checks, func(c *linters.Check) bool { return slices.Contains(GoRules, c.Analyzer) })
}

// heldReasons shortens GoRulesHeld for the log.
func heldReasons() string {
	const limit = 3
	if n := len(GoRulesHeld) - limit; n > 0 {
		return fmt.Sprintf("%s; and %d more", strings.Join(GoRulesHeld[:limit], "; "), n)
	}
	return strings.Join(GoRulesHeld, "; ")
}

// IsWorker marks a golyze built with Go rules, which never builds another.
var IsWorker bool

// SourceDir returns golyze's module root; golyzemain sets it.
var SourceDir = func() string { return "" }

// PrepareHeap readies the heap for a run that analyzes packages: golyze's
// command sets it to mark the heap for huge pages. Run calls it only past
// the no-change check, whose short runs it slowed by 12 to 14%.
var PrepareHeap = func() {}

// GoRuleDirs returns the rule directories holding a Go rule module, when the
// configuration enables a local rule that no pattern rule defines and this
// golyze does not carry Go rules yet: the run then needs a golyze built with
// them.
func GoRuleDirs(c *config.Config) ([]string, error) {
	if IsWorker {
		return nil, nil
	}
	mods := goModules(c.RuleDirs)
	if len(mods) == 0 {
		return nil, nil
	}
	rules, err := pattern.Load(c.RuleDirs)
	if err != nil {
		return nil, &ConfigError{err}
	}
	defined := map[string]bool{}
	for _, r := range rules {
		defined["local/"+r.Name] = true
	}
	for _, id := range c.Enabled() {
		if strings.HasPrefix(id, "local/") && !defined[id] {
			return mods, nil
		}
	}
	return nil, nil
}

// goModules returns the rule directories that hold a Go rule module.
func goModules(dirs []string) []string {
	var mods []string
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			mods = append(mods, d)
		}
	}
	return mods
}

// lookupRule finds the check of a rule ID, after registerLocal. Nil with no
// error is a local ID that may name a Go rule this golyze was not built
// with: the names are known only by building the rules.
func lookupRule(c *config.Config, id string) (*linters.Check, error) {
	chk, err := linters.Lookup(id)
	switch {
	case err == nil:
		return chk, nil
	case strings.HasPrefix(id, "local/") && unbuiltGoRules(c):
		return nil, nil
	}
	return nil, fmt.Errorf("%s%s", err, suggest(id))
}

// unbuiltGoRules reports whether the configuration sees Go rules that this
// golyze was not built with.
func unbuiltGoRules(c *config.Config) bool {
	return !IsWorker && len(goModules(c.RuleDirs)) > 0
}

// registerLocal registers the pattern rules visible from the configuration
// as the checks of the linter "local". A rule that fails to load is a
// configuration error, never skipped: a rule that silently does not run
// looks like a clean result.
func registerLocal(c *config.Config) error {
	rules, err := pattern.Load(c.RuleDirs)
	if err != nil {
		return err
	}
	l := &linters.Linter{Name: "local", Independent: true, Message: func(_ *linters.Check, msg string) string { return msg }}
	resolved := map[string]map[string]any{}
	for _, r := range rules {
		def, err := r.Resolve(nil)
		if err != nil {
			return err
		}
		resolved[r.Name] = def
		name := r.Name
		l.Checks = append(l.Checks, &linters.Check{
			Name:        r.Name,
			Analyzer:    r.Analyzer(func() map[string]any { return resolved[name] }),
			FindsByName: r.FindsByName(),
			Doc:         r.Message,
			Hint:        r.Hint,
			// A pattern rule sees syntax and types only.
			IgnoresGoMod: true,
		})
	}
	goRules := map[string]*analysis.Analyzer{}
	for _, a := range GoRules {
		if resolved[a.Name] != nil || goRules[a.Name] != nil {
			return fmt.Errorf("rule local/%s is defined twice (a pattern rule or another Go rule has the name)", a.Name)
		}
		goRules[a.Name] = a
		l.Checks = append(l.Checks, &linters.Check{Name: a.Name, Analyzer: a, FindsByName: len(GoRulesHeld) > 0, IgnoresGoMod: len(GoRulesHeld) == 0})
	}
	l.Declare = func() map[string][]linters.Option {
		out := map[string][]linters.Option{}
		for _, r := range rules {
			out[r.Name] = patternOptions(r, resolved[r.Name])
		}
		for name, a := range goRules {
			out[name] = goRuleOptions(a)
		}
		return out
	}
	// The Go rules are the same analyzers in every run, so an earlier run's
	// options must be gone before Declare takes their flags as the defaults.
	if old := linters.Get(l.Name); old != nil {
		if err := old.Configure(nil); err != nil {
			return err
		}
	}
	linters.Replace(l)
	return nil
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

// suggest names the rule ID nearest to id, among those of the checks and
// others.
func suggest(id string, others ...string) string {
	if ln, cn, ok := strings.Cut(id, "/"); ok {
		id = linters.Canonical(ln) + "/" + cn
	}
	ids := others
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			ids = append(ids, c.ID())
		}
	}
	return nearest(id, ids)
}

func nearest(id string, ids []string) string {
	best, bestD := "", 4
	for _, other := range ids {
		if d := distance(id, other); d < bestD {
			best, bestD = other, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(" (did you mean %s?)", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

// StdFacts computes the facts bundle of the standard library for the build
// the go command in dir describes, with every analyzer golyze has.
func StdFacts(dir string) (*stdfacts.Bundle, error) {
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{"std"}})
	if err != nil {
		return nil, err
	}
	key := stdfacts.Key(g.Toolchain, g.GoEnv, nil)
	if key == "" {
		return nil, fmt.Errorf("this build cannot have a standard library bundle (toolchain %q, env %v)", g.Toolchain, g.GoEnv)
	}
	var analyzers []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			analyzers = append(analyzers, c.Analyzer)
		}
	}
	facts := driver.FactAnalyzers(analyzers)
	fset := token.NewFileSet()
	dr := driver.Run(g, driver.Options{
		Fset:        fset,
		Roots:       g.Roots,
		Sizes:       types.SizesFor("gc", g.GoEnv["GOARCH"]),
		Analyzers:   facts,
		FactsOnly:   true,
		ExportFacts: true,
	})
	// Analyzer failures are not errors here: on a package with type errors
	// (cgo packages with a faked `import "C"`) a run as a dependency fails
	// the same way and keeps the facts exported until then, and so does
	// the bundle.
	b := &stdfacts.Bundle{Key: key, Flags: stdfacts.Flags(facts), Packages: map[string][]byte{}, Types: map[string][]byte{}}
	for _, p := range g.Packages {
		if !p.Standard {
			continue
		}
		u := dr.Units[p]
		if u == nil || u.Types == nil {
			continue
		}
		b.Packages[p.PkgPath] = dr.Facts[p]
		var buf bytes.Buffer
		if err := gcexportdata.Write(&buf, fset, u.Types); err != nil {
			return nil, fmt.Errorf("%s: %w", p.PkgPath, err)
		}
		b.Types[p.PkgPath] = buf.Bytes()
	}
	return b, nil
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func aliases() map[string]string {
	m := map[string]string{}
	for _, l := range linters.All() {
		for _, a := range l.Aliases {
			m[a] = l.Name
		}
	}
	return m
}

func errPos(err error) token.Position {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return list[0].Pos
	}
	return token.Position{}
}

func goarch() string {
	if a := os.Getenv("GOARCH"); a != "" {
		return a
	}
	return runtime.GOARCH
}
