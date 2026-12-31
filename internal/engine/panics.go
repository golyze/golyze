package engine

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

// lacking returns the rules that lack facts since an analyzer failed on a dependency:
// those that take facts from it there, and are on in a package that depends on it. An
// analyzer with facts runs on every dependency of the run, also on one that only packages
// without its rule import.
func (c *computation) lacking(e *driver.AnalyzerError) []*linters.Check {
	above := map[*load.Package]bool{e.Package: true}
	for _, p := range c.order { // each after what it imports
		above[p] = above[p] || slices.ContainsFunc(p.Imports, func(d *load.Package) bool { return above[d] })
	}
	return slices.DeleteFunc(slices.Clone(c.configs.checks), func(chk *linters.Check) bool {
		return !slices.Contains(driver.FactAnalyzers([]*analysis.Analyzer{chk.Analyzer}), e.Analyzer) ||
			!slices.ContainsFunc(c.linted, func(p *load.Package) bool { return above[p] && c.configs.runsOn(chk, p) })
	})
}

// addLacking adds the rules that lack facts to the failed ones, and leaves out the
// errors that leave no rule without any.
func (r *results) addLacking() {
	r.res.Errors = slices.DeleteFunc(r.res.Errors, func(err error) bool {
		e, ok := err.(*driver.AnalyzerError)
		if !ok || !e.Dependency {
			return false
		}
		rules := r.c.lacking(e)
		for _, chk := range rules {
			r.res.Failed = append(r.res.Failed, chk.ID())
		}
		return len(rules) == 0
	})
}

// foldFailures leaves one error for all panics of an analyzer, and one for all errors
// that it returned on dependencies, at the place of the first: an analyzer that fails
// often does so in every package, and each stack is some 30 lines. lacking has the
// rules that a failure on a dependency concerns.
func foldFailures(errs []error, checks []*linters.Check, lacking func(*driver.AnalyzerError) []*linters.Check) []error {
	type kind struct {
		analyzer *analysis.Analyzer
		panicked bool
	}
	of := func(err error) (e *driver.AnalyzerError, k kind, fold bool) {
		e, ok := err.(*driver.AnalyzerError)
		if !ok {
			return nil, kind{}, false
		}
		panicked := errors.As(e.Err, new(*driver.PanicError))
		return e, kind{e.Analyzer, panicked}, panicked || e.Dependency
	}
	failures := map[kind][]*driver.AnalyzerError{}
	for _, err := range errs {
		if e, k, fold := of(err); fold {
			failures[k] = append(failures[k], e)
		}
	}
	var out []error
	for _, err := range errs {
		_, k, fold := of(err)
		if !fold {
			out = append(out, err)
			continue
		}
		if all := failures[k]; len(all) > 0 {
			delete(failures, k)
			out = append(out, folded(all, checks, lacking))
		}
	}
	return out
}

// folded makes one error of the failures of an analyzer.
func folded(all []*driver.AnalyzerError, checks []*linters.Check, lacking func(*driver.AnalyzerError) []*linters.Check) error {
	// The packages of a run end in any order. One that is linted comes first, since its
	// code is what the user can look at.
	slices.SortFunc(all, func(a, b *driver.AnalyzerError) int {
		return cmp.Or(cmp.Compare(boolInt(a.Dependency), boolInt(b.Dependency)), cmp.Compare(a.Package.ID, b.Package.ID))
	})
	first := all[0]
	rules := rulesOf(checks, first.Analyzer)
	name := first.Analyzer.Name
	if len(rules) == 1 {
		name = rules[0].ID()
	}
	// go copies a package for the tests of others.
	packages := map[string]bool{}
	for _, e := range all {
		packages[e.Package.PkgPath] = true
		if e.Dependency {
			rules = append(rules, lacking(e)...)
		}
	}
	var ids []string
	for _, c := range rules {
		if !slices.Contains(ids, c.ID()) {
			ids = append(ids, c.ID())
		}
	}
	advice := ""
	switch len(ids) {
	case 0:
	case 1:
		advice = fmt.Sprintf("\nto run golyze without it, set %s to off in .golyze.yaml", ids[0])
	default:
		advice = fmt.Sprintf("\nto run golyze without it, set its rules to off in .golyze.yaml: %s", strings.Join(ids, ", "))
	}
	text, failed, stack := first.Err.Error(), "failed", ""
	if p := (*driver.PanicError)(nil); errors.As(first.Err, &p) {
		text, failed, stack = "panic: "+p.Value, "panicked", "\n"+strings.TrimSpace(GoRulesHere(p.Stack))
	}
	more := ""
	switch n := len(packages) - 1; n {
	case 0:
	case 1:
		more = fmt.Sprintf("\nit also %s in 1 other package", failed)
	default:
		more = fmt.Sprintf("\nit also %s in %d other packages", failed, n)
	}
	return fmt.Errorf("%s: %s: %s%s%s%s", first.Package.ID, name, text, more, advice, stack)
}
