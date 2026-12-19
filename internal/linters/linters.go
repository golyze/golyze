// Package linters registers the linters golt runs and the rule IDs of their
// checks. A linter is a set of go/analysis analyzers from upstream, run as
// they are; a rule ID is `linter/check`.
package linters

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// Check is one rule.
type Check struct {
	Linter   *Linter
	Name     string // the part after the slash in the rule ID
	Analyzer *analysis.Analyzer
	Default  bool // enabled by `golt:<linter>`
	Doc      string
}

// ID is the rule ID.
func (c *Check) ID() string { return c.Linter.Name + "/" + c.Name }

// Linter groups checks under one name, the name golangci-lint uses.
type Linter struct {
	Name    string
	Aliases []string // older golangci-lint names, accepted in //nolint
	Checks  []*Check
	// Message rewrites a diagnostic message, when the linter's output is
	// built by a wrapper rather than reported by the analyzer.
	Message func(c *Check, msg string) string
	// Configure applies rule options before a run; nil means the linter
	// takes no options.
	Configure func(opts map[string]map[string]any) error
	// Recommended marks the linters in `golt:recommended`, the same set as
	// golangci-lint's default linters.
	Recommended bool
}

var (
	mu       sync.Mutex
	registry = map[string]*Linter{}
	byAnalyz = map[*analysis.Analyzer]*Check{}
)

func register(l *Linter) {
	mu.Lock()
	defer mu.Unlock()
	if registry[l.Name] != nil {
		panic("linter registered twice: " + l.Name)
	}
	registry[l.Name] = l
	for _, c := range l.Checks {
		c.Linter = l
		if c.Doc == "" && c.Analyzer != nil {
			c.Doc = firstLine(c.Analyzer.Doc)
		}
		byAnalyz[c.Analyzer] = c
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// All lists the linters by name.
func All() []*Linter {
	mu.Lock()
	defer mu.Unlock()
	out := make([]*Linter, 0, len(registry))
	for _, l := range registry {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get returns a linter by name or alias.
func Get(name string) *Linter {
	mu.Lock()
	defer mu.Unlock()
	if l := registry[name]; l != nil {
		return l
	}
	for _, l := range registry {
		if slices.Contains(l.Aliases, name) {
			return l
		}
	}
	return nil
}

// Lookup finds a check by rule ID.
func Lookup(id string) (*Check, error) {
	ln, cn, ok := strings.Cut(id, "/")
	if !ok {
		return nil, fmt.Errorf("rule ID %q has no check part (want linter/check)", id)
	}
	l := Get(ln)
	if l == nil {
		return nil, fmt.Errorf("unknown linter %q in rule ID %q", ln, id)
	}
	for _, c := range l.Checks {
		if c.Name == cn {
			return c, nil
		}
	}
	return nil, fmt.Errorf("unknown rule %q", id)
}

// ForAnalyzer returns the check an analyzer reports for.
func ForAnalyzer(a *analysis.Analyzer) *Check {
	mu.Lock()
	defer mu.Unlock()
	return byAnalyz[a]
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
