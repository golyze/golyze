package deprecated

import (
	"go/types"
	"reflect"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
)

// Lazy computes the deprecation facts, for golyze's checks and for Analyzer.
// golyze stores the facts under its name.
var Lazy = &analysis.Analyzer{
	Name:       "fact_deprecated",
	Doc:        "Mark deprecated objects",
	Run:        deprecated,
	FactTypes:  []analysis.Fact{(*IsDeprecated)(nil), (*InModule)(nil)},
	ResultType: reflect.TypeFor[*LazyResult](),
}

// InModule is the fact of a package with a deprecation that belongs to a module, and so
// not to the standard library, although its path has no dot. Only the package itself
// knows: a path such as myapp/a does not tell.
type InModule struct{}

func (*InModule) AFact()         {}
func (*InModule) String() string { return "InModule" }

func exportInModule(pass *analysis.Pass) {
	if m := pass.Module; m != nil && m.Path != "" && !strings.Contains(pass.Pkg.Path(), ".") {
		pass.ExportPackageFact(&InModule{})
	}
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
	inModule map[*types.Package]bool
}

func (r *LazyResult) collect() {
	r.once.Do(func() {
		r.objects = map[types.Object]*IsDeprecated{}
		r.packages = map[*types.Package]*IsDeprecated{}
		r.inModule = map[*types.Package]bool{}
		for _, fact := range r.objFacts() {
			r.objects[fact.Object] = fact.Fact.(*IsDeprecated)
		}
		for _, fact := range r.pkgFacts() {
			switch f := fact.Fact.(type) {
			case *IsDeprecated:
				r.packages[fact.Package] = f
			case *InModule:
				r.inModule[fact.Package] = true
			}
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

// InModule reports whether pkg, which has a deprecation, has the InModule fact.
func (r *LazyResult) InModule(pkg *types.Package) bool {
	r.collect()
	return r.inModule[pkg]
}
