package deprecated

import (
	"go/types"
	"reflect"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// Lazy computes the deprecation facts, for golyze's checks and for Analyzer.
// golyze stores the facts under its name.
var Lazy = &analysis.Analyzer{
	Name:       "fact_deprecated",
	Doc:        "Mark deprecated objects",
	Run:        deprecated,
	FactTypes:  []analysis.Fact{(*IsDeprecated)(nil)},
	ResultType: reflect.TypeFor[*LazyResult](),
}

// LazyResult holds the deprecation facts the pass sees. It collects them on
// first use: only checks of root packages ask, and collecting every fact of
// every dependency for each package was most of the analyzer's time.
type LazyResult struct {
	once     sync.Once
	objFacts func() []analysis.ObjectFact
	pkgFacts func() []analysis.PackageFact
	objects  map[types.Object]*IsDeprecated
	packages map[*types.Package]*IsDeprecated
}

func (r *LazyResult) collect() {
	r.once.Do(func() {
		r.objects = map[types.Object]*IsDeprecated{}
		r.packages = map[*types.Package]*IsDeprecated{}
		for _, fact := range r.objFacts() {
			r.objects[fact.Object] = fact.Fact.(*IsDeprecated)
		}
		for _, fact := range r.pkgFacts() {
			r.packages[fact.Package] = fact.Fact.(*IsDeprecated)
		}
	})
}

// Object returns obj's deprecation, if it is deprecated.
func (r *LazyResult) Object(obj types.Object) (*IsDeprecated, bool) {
	r.collect()
	d, ok := r.objects[obj]
	return d, ok
}

// Package returns pkg's deprecation, if it is deprecated.
func (r *LazyResult) Package(pkg *types.Package) (*IsDeprecated, bool) {
	r.collect()
	d, ok := r.packages[pkg]
	return d, ok
}
