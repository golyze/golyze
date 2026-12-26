package purity

import (
	"go/types"
	"reflect"
	"sync"

	"honnef.co/go/tools/internal/passes/buildir"

	"golang.org/x/tools/go/analysis"
)

// Lazy computes the purity facts, for golyze's checks and for Analyzer.
// golyze stores the facts under its name.
var Lazy = &analysis.Analyzer{
	Name:       "fact_purity",
	Doc:        "Mark pure functions",
	Run:        purity,
	Requires:   []*analysis.Analyzer{buildir.Analyzer},
	FactTypes:  []analysis.Fact{(*IsPure)(nil)},
	ResultType: reflect.TypeFor[*LazyResult](),
}

// LazyResult holds the purity facts the pass sees. It collects them on first
// use: only checks of root packages ask, and collecting every fact of every
// dependency for each package was most of the analyzer's time.
type LazyResult struct {
	once  sync.Once
	facts func() []analysis.ObjectFact
	pure  map[*types.Func]bool
}

// Pure reports whether fn is pure.
func (r *LazyResult) Pure(fn *types.Func) bool {
	r.once.Do(func() {
		r.pure = map[*types.Func]bool{}
		for _, fact := range r.facts() {
			r.pure[fact.Object.(*types.Func)] = true
		}
	})
	return r.pure[fn]
}
