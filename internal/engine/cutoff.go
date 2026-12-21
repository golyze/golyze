package engine

import (
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/check"
	"github.com/wadackel/golyze/internal/load"
)

// refCutoff keeps a package's entry when the API of a dependency changed
// but nothing the package refers to in it did. A computed package records
// the objects it refers to in each dependency with their hashes
// (objectHasher); a later run that finds a dependency's API changed hashes
// those objects again in the dependency's new types.
type refCutoff struct {
	state   map[*load.Package]*pkgState
	objects *objectHasher
	// frozen holds the API hash of each package no edit can change
	// (frozenAPIs): it is not described, and records no references.
	frozen map[*load.Package]cache.Key
	// hasCachedImporter marks the packages some importer has an entry for:
	// only their types can be asked for.
	hasCachedImporter map[*load.Package]bool
	importers         map[*load.Package][]*load.Package
	byPath            map[*load.Package]map[string]*load.Package
	logf              func(string, ...any)
}

func newRefCutoff(order []*load.Package, state map[*load.Package]*pkgState, modcache string, logf func(string, ...any)) *refCutoff {
	c := &refCutoff{
		state:             state,
		frozen:            frozenAPIs(order, state, modcache),
		hasCachedImporter: map[*load.Package]bool{},
		importers:         map[*load.Package][]*load.Package{},
		byPath:            map[*load.Package]map[string]*load.Package{},
		logf:              logf,
	}
	std := map[string]bool{}
	for _, p := range order {
		if p.Standard {
			std[p.PkgPath] = true
		}
		for _, d := range deps(p) {
			c.importers[d] = append(c.importers[d], p)
			if state[p].entry != nil {
				c.hasCachedImporter[d] = true
			}
		}
	}
	c.objects = newObjectHasher(func(p *types.Package) bool { return std[p.Path()] })
	c.objects.fixed = map[string]cache.Key{}
	for p, k := range c.frozen {
		if !p.Standard {
			c.objects.fixed[p.PkgPath] = k
		}
	}
	return c
}

// records reports whether p's check records what it refers to.
func (c *refCutoff) records(p *load.Package) bool {
	_, ok := c.frozen[p]
	return !ok
}

// finish takes what a computed package's check gives the cutoff: its API
// hash, its types when an importer may ask for them, and its references.
func (c *refCutoff) finish(p *load.Package, u *check.Unit) {
	st := c.state[p]
	if k, ok := c.frozen[p]; ok {
		st.api = k
		return
	}
	if u.Types == nil {
		return
	}
	st.checked = true
	own, foreign := apiHash(u.Types, c.objects)
	st.api = deepAPI(own, foreign, c.objects)
	// An importer with an entry asks for the types of a dependency whose
	// API changed, or of one computed for them (needsTypes).
	if c.hasCachedImporter[p] && (st.entry == nil || st.entry.API != st.api || st.forced) {
		st.types = u.Types
	}
	st.used, st.dot = u.Refers, u.DotImports
}

// pendingRefs is a package's references, grouped by dependency, with the
// hashes left to fill off the wave's lock.
type pendingRefs struct {
	rs   *refSet
	objs [][]types.Object
}

// refsOf groups what a package computed in this run refers to by
// dependency, or returns nil when it refers to a package it cannot place.
func (c *refCutoff) refsOf(p *load.Package) *pendingRefs {
	st := c.state[p]
	if !st.checked {
		return nil
	}
	idx := c.byPath[p]
	if idx == nil {
		idx = pkgsByPath(p)
		c.byPath[p] = idx
	}
	pr := &pendingRefs{rs: &refSet{}}
	for _, path := range st.dot {
		d := idx[path]
		if d == nil {
			return nil
		}
		pr.rs.Dot = append(pr.rs.Dot, d.ID)
	}
	byDep := map[string][]types.Object{}
	depAPI := map[string]cache.Key{}
	for _, obj := range st.used {
		path := obj.Pkg().Path()
		if path == "unsafe" || path == "C" { // no package to list, and fixed
			continue
		}
		d := idx[path]
		if d == nil {
			return nil
		}
		if !d.Standard {
			byDep[d.ID] = append(byDep[d.ID], obj)
			depAPI[d.ID] = c.state[d].api
		}
	}
	for _, id := range slices.Sorted(maps.Keys(byDep)) {
		objs := byDep[id]
		slices.SortFunc(objs, func(a, b types.Object) int { return strings.Compare(a.Name(), b.Name()) })
		names := make([]string, len(objs))
		for i, o := range objs {
			names[i] = o.Name()
		}
		pr.rs.Deps = append(pr.rs.Deps, depObjects{Pkg: id, API: depAPI[id], Names: names})
		pr.objs = append(pr.objs, objs)
	}
	return pr
}

// fillRefs hashes the objects of pr and encodes it for pkgEntry.Refs.
func (c *refCutoff) fillRefs(pr *pendingRefs) []byte {
	for i, objs := range pr.objs {
		h := cache.NewHasher("objects")
		for _, o := range objs {
			h.String(o.Name()).Key(c.objects.hash(o))
		}
		pr.rs.Deps[i].Hash = h.Sum()
	}
	return encodeRefs(pr.rs)
}

// validThroughRefs reports whether p's entry still holds although the API
// of some dependencies changed: their facts are the same, none is imported
// with a dot, and the objects p refers to in each are as recorded: its API
// is the one they were recorded under, or its types hash them the same.
// On success p's entry is to be written again with what holds now.
func (c *refCutoff) validThroughRefs(p *load.Package) bool {
	st := c.state[p]
	e := st.entry
	if e == nil || len(e.Refs) == 0 {
		return false
	}
	now := depRefs(p, c.state)
	if len(now) != len(e.Deps) {
		return false
	}
	changed := map[string]bool{}
	for i := range now {
		if now[i].ID != e.Deps[i].ID || now[i].FactsDigest != e.Deps[i].FactsDigest {
			return false
		}
		if now[i].API != e.Deps[i].API {
			changed[now[i].ID] = true
		}
	}
	rs := decodeRefs(e.Refs)
	if rs == nil {
		return false
	}
	for _, id := range rs.Dot {
		if changed[id] {
			return false
		}
	}
	byID := map[string]*load.Package{}
	for _, d := range st.depList(p) {
		byID[d.ID] = d
	}
	for _, r := range rs.Deps {
		if !changed[r.Pkg] {
			continue
		}
		d := byID[r.Pkg]
		if d == nil {
			return false
		}
		ds := c.state[d]
		if ds.api == r.API {
			continue
		}
		if ds.types == nil {
			return false
		}
		if k, ok := c.objects.hashObjects(ds.types.Scope(), r.Names); !ok || k != r.Hash {
			if os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
				c.logf("refs %s: objects of %s changed", p.ID, r.Pkg)
			}
			return false
		}
	}
	for i := range rs.Deps {
		if d := byID[rs.Deps[i].Pkg]; d != nil {
			rs.Deps[i].API = c.state[d].api
		}
	}
	st.refs = encodeRefs(rs)
	st.rewrite = true
	return true
}

// needsTypes reports a package to compute although its entry holds: an
// importer's entry recorded what it refers to in the package under another
// API than the entry's, so only the package's types can tell whether the
// importer's entry holds. One package checked again costs less than its
// importers.
func (c *refCutoff) needsTypes(p *load.Package) bool {
	api := c.state[p].entry.API
	for _, i := range c.importers[p] {
		is := c.state[i]
		if is.entry == nil || is.decided || len(is.entry.Refs) == 0 {
			continue
		}
		for _, d := range is.entry.Deps {
			if d.ID != p.ID || d.API == api {
				continue
			}
			if rs := decodeRefs(is.entry.Refs); rs != nil {
				for _, r := range rs.Deps {
					if r.Pkg == p.ID && r.API != api {
						return true
					}
				}
			}
		}
	}
	return false
}
