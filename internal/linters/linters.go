// Package linters registers the linters golyze runs and the rule IDs of their
// checks. A linter is a set of go/analysis analyzers from upstream, run as
// they are; a rule ID is `linter/check`.
package linters

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/gone"
)

// Check is one rule.
type Check struct {
	rank     int
	Linter   *Linter
	Name     string // the part after the slash in the rule ID
	Analyzer *analysis.Analyzer
	Default  bool // enabled by `golyze:<linter>`
	Doc      string
	Hint     string // what to do instead, for checks that carry one
	// Local: the check's diagnostics in a file depend only on that file's
	// syntax and the package's types and facts, so golyze runs it without
	// the files whose diagnostics are dropped (driver.Options.Local).
	Local bool
	// FindsByName: the check looks up objects of imported packages by
	// name, so its diagnostics can depend on objects the source never
	// refers to. While one is enabled, an importer's entry holds only
	// while every API it sees does.
	FindsByName bool
	// IgnoresGoMod: the check takes nothing from go.mod but what go/types
	// and analysis.Pass.Module tell it. While every enabled check does,
	// an edit of go.mod keeps the results of the packages whose module
	// path, version and go line stay the same. Unset is the safe default:
	// a check that reads the file itself would report from the old one.
	IgnoresGoMod bool
	// Reads lists the files that the analyzer reads by itself for the package
	// in dir, with options as Configure takes them. A change to one of them
	// computes the package again. Nil, it reads none but those of the pass
	// and go.mod.
	Reads func(dir string, options map[string]any) []Read
	// NamesPackage: the check is about the name of a package. It reports it in
	// every file, of which golyze keeps one for a package and its external test:
	// the configuration, which the check does not see, can leave out any file.
	NamesPackage bool
	// GoMod: the check reports in the go.mod of a package's module, so the
	// configuration of that file decides whether it runs, too.
	GoMod bool
	// AlwaysOn: the check runs at the level error, and a configuration that
	// names it is an error.
	AlwaysOn bool
	// NeedsRecord: the check compares with what a person recorded, so it is off
	// without a golyze.yaml, where golyze must work without preparation.
	NeedsRecord bool
	// Fixable: the check can offer fixes with its findings, so golyze.yaml can
	// say whether they are safe. Registration sets it for the built-in checks.
	Fixable bool
	// Style: the check is about style, so golyze rule demote can lower it. It is
	// set for the built-in checks that styleRules lists.
	Style bool
	// FixSafe: the file of a pattern rule declares its fix safe.
	FixSafe bool
}

// ID is the rule ID.
func (c *Check) ID() string { return c.Linter.Name + "/" + c.Name }

// Read is a file that a check reads by itself. It need not exist.
type Read struct {
	Path string // a relative one is in the working directory
	// Presence: only whether something is at Path counts.
	Presence bool
	// Glob: Path is a pattern of filepath.Glob, and the files it matches count.
	Glob bool
}

// Linter groups checks under one name, the name golangci-lint uses.
type Linter struct {
	Name    string
	Aliases []string // older golangci-lint names, as in its configuration and //nolint
	Checks  []*Check
	// Message rewrites a diagnostic message, when the linter's output is
	// built by a wrapper rather than reported by the analyzer.
	Message func(c *Check, msg string) string
	// NamesCheck says that the messages Message returns start with the
	// check's name and a colon.
	NamesCheck bool
	// Declare lists the options of each check, by check name; nil means the
	// linter takes none. It is the only list of them: Configure rejects any
	// other option, and puts these back to their defaults for each run.
	Declare func() map[string][]Option
	// Apply hands the options to analyzers that do not read them where
	// Declare keeps them, such as one built from its settings. Configure
	// calls it after setting them.
	Apply func() error
	// Forget drops what the analyzers remember of the packages of a run.
	Forget func()
	// Independent: the options of a check change no finding of another check,
	// unless both declare them. Unset is the safe default: one run of an
	// analyzer can serve several checks, and what it reports for one can
	// depend on the options of another.
	Independent bool
	// Migrate turns golangci-lint's settings for the linter into the
	// checks they enable, each with its options. Nil means golangciMigrations,
	// or without an entry there the default checks.
	Migrate func(settings map[string]any) (map[string]map[string]any, error)
	// Reporter marks linters that golangci-lint runs through an issues
	// reporter; their issues come first in its output, which decides which
	// issue survives when it keeps one per line.
	Reporter bool
	// PhysicalPos marks linters whose golangci-lint wrapper reports the
	// position as written in the file, ignoring //line directives.
	PhysicalPos bool

	declare    sync.Once
	declared   map[string][]Option
	configured bool
}

// Rank orders checks the way golangci-lint orders their issues before it
// drops all but the first on each line: reporter linters, then go/analysis
// linters by name, each in registration order.
func (c *Check) Rank() int {
	mu.Lock()
	defer mu.Unlock()
	return c.rank
}

var (
	mu sync.Mutex
	// registry holds one linter by name, but for the repository's rules: each
	// directory of them is a linter of its own (see Replace).
	registry = map[string][]*Linter{}
	// byAnalyz lists the built-in check of an analyzer before that of a Go
	// rule, which can be the same published analyzer.
	byAnalyz = map[*analysis.Analyzer][]*Check{}
)

// Replace registers the linters called name, whose checks come from the
// configuration, such as the repository's own rules, in place of any earlier
// ones. Several can share the name: two directories can each define a rule
// with the same ID, and Configure tells the checks of one linter by name.
func Replace(name string, ls ...*Linter) {
	mu.Lock()
	defer mu.Unlock()
	for _, old := range registry[name] {
		for _, c := range old.Checks {
			byAnalyz[c.Analyzer] = slices.DeleteFunc(byAnalyz[c.Analyzer], func(o *Check) bool { return o == c })
			if len(byAnalyz[c.Analyzer]) == 0 {
				delete(byAnalyz, c.Analyzer)
			}
		}
	}
	delete(registry, name)
	for _, l := range ls {
		add(l)
	}
	rerank()
}

func register(l *Linter) {
	mu.Lock()
	defer mu.Unlock()
	if registry[l.Name] != nil {
		panic("linter registered twice: " + l.Name)
	}
	add(l)
	rerank()
}

func add(l *Linter) {
	registry[l.Name] = append(registry[l.Name], l)
	for _, c := range l.Checks {
		c.Linter = l
		c.Style = slices.Contains(styleRules[l.Name], c.Name)
		c.Fixable = c.Fixable || slices.Contains(fixable[l.Name], c.Name)
		if c.Doc == "" && c.Analyzer != nil {
			c.Doc = firstLine(c.Analyzer.Doc)
		}
		byAnalyz[c.Analyzer] = append(byAnalyz[c.Analyzer], c)
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// rerank recomputes Check.rank after a registration.
func rerank() {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := registry[names[i]][0], registry[names[j]][0]
		if a.Reporter != b.Reporter {
			return a.Reporter
		}
		return names[i] < names[j]
	})
	r := 0
	for _, n := range names {
		for _, l := range registry[n] {
			for _, c := range l.Checks {
				c.rank = r
				r++
			}
		}
	}
}

// All lists the linters by name.
func All() []*Linter {
	mu.Lock()
	defer mu.Unlock()
	out := make([]*Linter, 0, len(registry))
	for _, ls := range registry {
		out = append(out, ls...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Local lists the analyzers of local checks.
func Local() map[*analysis.Analyzer]bool {
	mu.Lock()
	defer mu.Unlock()
	out := map[*analysis.Analyzer]bool{}
	for _, ls := range registry {
		for _, l := range ls {
			for _, c := range l.Checks {
				if c.Local {
					out[c.Analyzer] = true
				}
			}
		}
	}
	return out
}

// OwnRequirements lists the analyzers that only checks of the linter require,
// but for those with facts: the options of the linter can change their
// results, while an analyzer that several linters require reads none.
func (l *Linter) OwnRequirements() map[*analysis.Analyzer]bool {
	own, others := map[*analysis.Analyzer]bool{}, map[*analysis.Analyzer]bool{}
	for _, other := range All() {
		set := others
		if other == l {
			set = own
		}
		for _, c := range other.Checks {
			addRequired(set, c.Analyzer)
		}
	}
	maps.DeleteFunc(own, func(a *analysis.Analyzer, _ bool) bool { return others[a] || len(a.FactTypes) > 0 })
	return own
}

// addRequired adds what a requires, directly or not, to set.
func addRequired(set map[*analysis.Analyzer]bool, a *analysis.Analyzer) {
	for _, r := range a.Requires {
		if !set[r] {
			set[r] = true
			addRequired(set, r)
		}
	}
}

// Get returns a built-in linter by name. It takes no aliases: rule IDs and
// presets with one are unknown.
func Get(name string) *Linter {
	if ls := Named(name); len(ls) > 0 {
		return ls[0]
	}
	return nil
}

// Named returns the linters called name: none, one, or those of Replace.
func Named(name string) []*Linter {
	mu.Lock()
	defer mu.Unlock()
	return registry[name]
}

// Canonical returns the name of the linter that has name as an alias, or
// name itself. Only //nolint comments and golangci-lint's configuration use
// aliases.
func Canonical(name string) string {
	mu.Lock()
	defer mu.Unlock()
	for _, ls := range registry {
		if slices.Contains(ls[0].Aliases, name) {
			return ls[0].Name
		}
	}
	return name
}

// Aliases maps the older names that //nolint comments may use to the linters.
func Aliases() map[string]string {
	out := map[string]string{}
	for _, l := range All() {
		for _, a := range l.Aliases {
			out[a] = l.Name
		}
	}
	return out
}

// Gone tells what became of a rule that golyze had once.
func Gone(id string) (gone.Fate, bool) {
	f, ok := gone.Rule(id)
	if !ok || f.Now == "" {
		return f, ok
	}
	ln, cn, _ := strings.Cut(f.Now, "/")
	if l := Get(ln); l == nil || findCheck(l, cn) == nil {
		return gone.Fate{}, false
	}
	return f, true
}

// Lookup finds a check by rule ID, the first of several. Its error has a gone.Fate
// for one that golyze had once.
func Lookup(id string) (*Check, error) {
	if f, ok := Gone(id); ok {
		return nil, fmt.Errorf("unknown rule %q: %w", id, f)
	}
	ln, cn, ok := strings.Cut(id, "/")
	if !ok {
		return nil, fmt.Errorf("rule ID %q has no check part (want linter/check)", id)
	}
	ls := Named(ln)
	if len(ls) == 0 {
		return nil, fmt.Errorf("unknown linter %q in rule ID %q", ln, id)
	}
	for _, l := range ls {
		for _, c := range l.Checks {
			if c.Name == cn {
				return c, nil
			}
		}
	}
	return nil, fmt.Errorf("unknown rule %q", id)
}

// ChecksOf returns every check an analyzer reports for.
func ChecksOf(a *analysis.Analyzer) []*Check {
	mu.Lock()
	defer mu.Unlock()
	return slices.Clone(byAnalyz[a])
}

// Text is the message as golangci-lint prints it: prefixed with the
// analyzer name when the linter has several analyzers.
func (c *Check) Text(msg string) string {
	if c.Linter.Message != nil {
		return c.Linter.Message(c, msg)
	}
	if c.Analyzer.Name == c.Linter.Name {
		return msg
	}
	return c.Analyzer.Name + ": " + msg
}

// TextPrefix is what every message of the check starts with, such as
// "SA1019: ", or "" when its messages do not name it.
func (c *Check) TextPrefix() string {
	switch {
	case c.Linter.NamesCheck:
		return c.Name + ": "
	case c.Linter.Message != nil || c.Analyzer.Name == c.Linter.Name:
		return ""
	}
	return c.Analyzer.Name + ": "
}
