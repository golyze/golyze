package deprecated

import (
	"go/types"
	"reflect"
	"strings"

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

// LazyResult reads the deprecation facts the pass sees one at a time: only checks of
// root packages ask, and collecting every fact of every dependency for each package was
// most of the analyzer's time.
type LazyResult struct {
	object   func(types.Object, analysis.Fact) bool
	pkg      func(*types.Package, analysis.Fact) bool
	objFacts func() []analysis.ObjectFact
	pkgFacts func() []analysis.PackageFact
}

// Object returns obj's deprecation, if it is deprecated.
func (r *LazyResult) Object(obj types.Object) (*IsDeprecated, bool) {
	d := new(IsDeprecated)
	return d, r.object(obj, d)
}

// Package returns pkg's deprecation, if it is deprecated.
func (r *LazyResult) Package(pkg *types.Package) (*IsDeprecated, bool) {
	d := new(IsDeprecated)
	return d, r.pkg(pkg, d)
}

// InModule reports whether pkg, which has a deprecation, has the InModule fact.
func (r *LazyResult) InModule(pkg *types.Package) bool {
	return r.pkg(pkg, new(InModule))
}
