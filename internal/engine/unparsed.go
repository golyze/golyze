package engine

import (
	"slices"

	"github.com/golyze/golyze/internal/load"
)

// importersOfUnparsed has a package that does not parse computed in one wave
// with all that import it, directly or not.
//
// They are not analyzed either, but how the driver reads one of them decides
// whether it passes that on: an import that only function bodies use counts when
// the package, or its variant with tests, is a root of the same driver run. Wave
// by wave, or taken from an entry of a run with other targets, one could seem
// sound to its importers, unlike in a run on an empty cache.
type importersOfUnparsed struct {
	order  []*load.Package
	state  map[*load.Package]*pkgState
	linted map[string]bool // the paths of the roots
	known  map[*load.Package]bool
	next   []*load.Package
}

func newImportersOfUnparsed(order, roots []*load.Package, state map[*load.Package]*pkgState) *importersOfUnparsed {
	u := &importersOfUnparsed{order: order, state: state, linted: map[string]bool{}, known: map[*load.Package]bool{}}
	for _, r := range roots {
		u.linted[r.PkgPath] = true
	}
	return u
}

// after looks for packages that did not parse in the wave that computed misses.
// Unless the wave had all that import them, compute returns them all.
func (u *importersOfUnparsed) after(misses []*load.Package) {
	found := false
	for _, p := range misses {
		if u.state[p].unparsed && !u.known[p] {
			u.known[p], found = true, true
		}
	}
	if !found {
		return
	}
	in := map[*load.Package]bool{}
	for _, p := range misses {
		in[p] = true
	}
	reach, all := map[*load.Package]bool{}, true
	for _, p := range u.order {
		if u.known[p] || slices.ContainsFunc(u.imports(p), func(d *load.Package) bool { return reach[d] }) {
			reach[p] = true
			all = all && in[p]
			u.next = append(u.next, p)
		}
	}
	if all {
		u.next = nil
	}
}

// imports are those through which the error of another package can reach p.
func (u *importersOfUnparsed) imports(p *load.Package) []*load.Package {
	switch st := u.state[p]; {
	case st.outcome.Standing == unreferenced:
		return nil
	case u.linted[p.PkgPath]:
		return deps(p)
	default:
		return st.depList(p)
	}
}

// compute returns the packages to compute in the next wave whatever the cache
// has, and marks them so.
func (u *importersOfUnparsed) compute() []*load.Package {
	next := u.next
	u.next = nil
	for _, p := range next {
		st := u.state[p]
		st.decided, st.miss = false, true
		if u.linted[p.PkgPath] {
			st.pruned, st.deps = false, nil
		}
	}
	return next
}
