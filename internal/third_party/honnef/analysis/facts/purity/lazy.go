package purity

import (
	"go/types"
	"reflect"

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

// LazyResult answers from the purity facts the pass sees, one function at a
// time: only checks of root packages ask, and about few functions.
type LazyResult struct {
	pass *analysis.Pass
}

// MayBePure reports whether a function can have the fact, by all but its body.
func MayBePure(fn *types.Func) bool {
	fn = fn.Origin()
	sig := fn.Signature()
	if sig.Results().Len() == 0 {
		return false
	}
	if _, ok := pureStdlib[fn.FullName()]; ok || sig.TypeParams().Len() > 0 || sig.RecvTypeParams().Len() > 0 {
		return true
	}
	if r := sig.Recv(); r != nil && !isBasic(r.Type()) {
		return false
	}
	for v := range sig.Params().Variables() {
		if !isBasic(v.Type()) {
			return false
		}
	}
	return true
}

// Pure reports whether fn is pure.
func (r *LazyResult) Pure(fn *types.Func) bool {
	return fn != nil && r.pass.ImportObjectFact(fn, new(IsPure))
}
