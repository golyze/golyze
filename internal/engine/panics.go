package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
)

// foldPanics leaves one error for all panics of an analyzer, at the place of the
// first: an analyzer that panics often does so in every package, and each stack is
// some 30 lines.
func foldPanics(errs []error, checks []*linters.Check) []error {
	panics := map[*analysis.Analyzer][]*driver.PanicError{}
	for _, err := range errs {
		if p, ok := err.(*driver.PanicError); ok {
			panics[p.Analyzer] = append(panics[p.Analyzer], p)
		}
	}
	var out []error
	for _, err := range errs {
		p, ok := err.(*driver.PanicError)
		if !ok {
			out = append(out, err)
			continue
		}
		all := panics[p.Analyzer]
		if len(all) == 0 {
			continue
		}
		delete(panics, p.Analyzer)
		// The packages of a run end in any order.
		first := slices.MinFunc(all, func(a, b *driver.PanicError) int { return cmp.Compare(a.Package, b.Package) })
		var rules []string
		for _, c := range rulesOf(checks, p.Analyzer) {
			rules = append(rules, c.ID())
		}
		name, advice := p.Analyzer.Name, ""
		switch len(rules) {
		case 0:
		case 1:
			name, advice = rules[0], fmt.Sprintf("\nto run golyze without it, set %s to off in .golyze.yaml", rules[0])
		default:
			advice = fmt.Sprintf("\nto run golyze without it, set its rules to off in .golyze.yaml: %s", strings.Join(rules, ", "))
		}
		more := ""
		switch n := len(all) - 1; n {
		case 0:
		case 1:
			more = "\nit also panicked in 1 other package"
		default:
			more = fmt.Sprintf("\nit also panicked in %d other packages", n)
		}
		out = append(out, fmt.Errorf("%s: %s: panic: %s%s%s\n%s", first.Package, name, first.Value, more, advice, strings.TrimSpace(GoRulesHere(first.Stack))))
	}
	return out
}
