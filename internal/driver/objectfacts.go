package driver

import (
	"cmp"
	"crypto/sha256"
	"go/types"
	"maps"
	"reflect"
	"slices"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/facts/purity"
)

// ObjectFacts is the digest of what importers can read of the facts about a function of a
// package, or about the methods of a type. An importer reads it only when it refers to
// the object, or to one whose type leads to it.
type ObjectFacts struct {
	Name   string
	Digest [32]byte
}

// perFunction has, by fact type, the analyzers whose facts are about functions and that
// look up only functions that the analyzed package can call. Nothing lists them.
var perFunction = map[string]bool{
	"github.com/golyze/golyze/internal/third_party/xtools/printf.isWrapper": true,
	"golang.org/x/tools/go/analysis/passes/ctrlflow.noReturn":               true,
	"honnef.co/go/tools/analysis/facts/purity.IsPure":                       true, // but see listsPure
	"honnef.co/go/tools/analysis/facts/nilness.nilnessFact":                 true,
}

// listsPure reports whether one of analyzers makes a list of all pure functions, as
// purity.Analyzer does for a Go rule that requires it. No built-in rule does.
func listsPure(analyzers []*analysis.Analyzer) bool {
	return slices.ContainsFunc(analyzers, func(a *analysis.Analyzer) bool { return a.ResultType == reflect.TypeFor[purity.Result]() })
}

// objectDigests collects what the digests of ObjectFacts cover.
type objectDigests struct {
	pkg       *types.Package
	listsPure bool
	content   map[string][]byte
}

// owner returns the name of the package-level object that other packages have to refer to
// for a call of fn. It is empty when there is none, as for a method of an interface, which
// another interface can have too. visible is false when they cannot call fn.
func owner(fn *types.Func) (name string, visible bool) {
	if !fn.Exported() {
		return "", false
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return fn.Name(), true
	}
	t := types.Unalias(recv.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok && !types.IsInterface(n) && n.Obj().Parent() == fn.Pkg().Scope() {
		return n.Obj().Name(), true
	}
	return "", true
}

// take adds a fact and reports whether that is all: it is false for a fact that every
// importer has to depend on.
func (d *objectDigests) take(a *analysis.Analyzer, gf gobFact, obj types.Object) (bool, error) {
	fn, ok := obj.(*types.Func)
	if !ok || !perFunction[factType(a)] || d.listsPure && factType(a) == "honnef.co/go/tools/analysis/facts/purity.IsPure" {
		return false, nil
	}
	name, visible := owner(fn)
	if !visible {
		return true, nil
	}
	if name == "" {
		return false, nil
	}
	b := appendString(appendString(d.content[name], a.Name), fn.Name())
	b, err := appendFact(b, gf.Fact)
	d.content[name] = b
	return true, err
}

// takeEntries adds the entries of an analyzer of entryPerFunction.
func (d *objectDigests) takeEntries(a *analysis.Analyzer, facts []gobFact) error {
	scope := d.pkg.Scope()
	for _, gf := range facts {
		entries := reflect.ValueOf(gf.Fact).Elem()
		add := func(name string, fn *types.Func) error {
			// An instance of a generic function belongs to no package in go/ssa.
			if !fn.Exported() || isGeneric(fn) {
				return nil
			}
			// FullName is the name in go/ssa of any other.
			v := entries.MapIndex(reflect.ValueOf(fn.FullName()))
			if !v.IsValid() {
				return nil
			}
			b := appendString(appendString(d.content[name], a.Name), fn.Name())
			b, err := appendValue(b, v)
			d.content[name] = b
			return err
		}
		for _, name := range scope.Names() {
			switch obj := scope.Lookup(name).(type) {
			case *types.Func:
				if err := add(name, obj); err != nil {
					return err
				}
			case *types.TypeName:
				// Another package can have a value of an unexported type.
				if t, ok := obj.Type().(*types.Named); ok && t.Obj() == obj {
					for _, m := range slices.SortedFunc(t.Methods(), func(a, b *types.Func) int { return cmp.Compare(a.Name(), b.Name()) }) {
						if err := add(name, m); err != nil {
							return err
						}
					}
				}
			}
		}
	}
	return nil
}

func (d *objectDigests) digests() []ObjectFacts {
	var out []ObjectFacts
	for _, name := range slices.Sorted(maps.Keys(d.content)) {
		out = append(out, ObjectFacts{name, sha256.Sum256(d.content[name])})
	}
	return out
}
