package linters

import (
	"fmt"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// delegate is an analyzer that runs another one, built from the options
// known at run time, because the upstream analyzer takes its settings as
// constructor arguments, or because one upstream analyzer serves several
// checks and each check keeps only its own diagnostics.
type delegate struct {
	*analysis.Analyzer
	mu    sync.RWMutex
	inner *analysis.Analyzer
	build func() (*analysis.Analyzer, error)
}

// newDelegate builds the delegate with build's current result; keep, when
// not nil, selects which of the inner analyzer's diagnostics are reported.
func newDelegate(name string, keep func(analysis.Diagnostic) bool, build func() (*analysis.Analyzer, error)) *delegate {
	d := &delegate{build: build}
	if err := d.rebuild(); err != nil {
		panic(fmt.Sprintf("%s: %v", name, err))
	}
	d.Analyzer = &analysis.Analyzer{
		Name:             name,
		Doc:              d.inner.Doc,
		URL:              d.inner.URL,
		Requires:         d.inner.Requires,
		FactTypes:        d.inner.FactTypes,
		RunDespiteErrors: d.inner.RunDespiteErrors,
		Run: func(pass *analysis.Pass) (any, error) {
			d.mu.RLock()
			inner := d.inner
			d.mu.RUnlock()
			p := *pass
			p.Analyzer = inner
			if keep != nil {
				report := pass.Report
				p.Report = func(diag analysis.Diagnostic) {
					if keep(diag) {
						report(diag)
					}
				}
			}
			return inner.Run(&p)
		},
	}
	return d
}

// rebuild replaces the inner analyzer with a fresh one, after the build
// function's inputs changed.
func (d *delegate) rebuild() error {
	a, err := d.build()
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.inner = a
	d.mu.Unlock()
	return nil
}

// configureChecks hands each check's options to fn and fails on a check
// the linter does not have.
func configureChecks(l *Linter, opts map[string]map[string]any, fn func(c *Check, o map[string]any) error) error {
	for name, o := range opts {
		c := findCheck(l, name)
		if c == nil {
			return fmt.Errorf("%s/%s: unknown check", l.Name, name)
		}
		if err := fn(c, o); err != nil {
			return err
		}
	}
	return nil
}

// setAnalyzerFlags sets the analyzer flag that each option key maps to.
func setAnalyzerFlags(id string, a *analysis.Analyzer, opts map[string]any, flags map[string]string) error {
	for k, v := range opts {
		name, ok := flags[k]
		if !ok {
			return unknownOption(k, "%s: unknown option %q", id, k)
		}
		if err := a.Flags.Set(name, flagValue(v)); err != nil {
			return fmt.Errorf("%s: option %q: %w", id, k, err)
		}
	}
	return nil
}

// mustSetFlag sets an analyzer flag to a default that golangci-lint passes.
func mustSetFlag(a *analysis.Analyzer, name, value string) {
	if err := a.Flags.Set(name, value); err != nil {
		panic(fmt.Sprintf("%s: flag %s: %v", a.Name, name, err))
	}
}
