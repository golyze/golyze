package engine

import (
	"crypto/rand"
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/load"
)

// refCutoff keeps a package's entry when the API of a dependency changed
// but nothing the package refers to in it did. A computed package records
// the objects it refers to in each dependency with their hashes
// (objectHasher); a later run that finds a dependency's API changed hashes
// those objects again in the dependency's new types.
type refCutoff struct {
	state   map[*load.Package]*pkgState
	objects *objectHasher
	// frozen gives the API hash of each package no edit can change: it is
	// not described, and records no references.
	frozen *frozenAPIs
	// hasCachedImporter marks the packages some importer has an entry for:
	// only their types can be asked for. It and the cutoff's other indexes
	// are built when first needed, as a run with no change needs none.
	hasCachedImporter func() map[*load.Package]bool
	byPath            map[*load.Package]map[string]*load.Package
	logf              func(string, ...any)
	// placed maps the packages of the type checks to those of the graph,
	// for the facts their objects are hashed with (place).
	placed sync.Map // *types.Package → *load.Package
	// off: an enabled check finds objects by name; no references are
	// recorded.
	off bool
	// wide: a Go rule may look at anything a package an importer reaches
	// declares or imports, so its API stands for all of that.
	wide bool
}

func newRefCutoff(order []*load.Package, state map[*load.Package]*pkgState, modcache string, off, wide bool, logf func(string, ...any)) *refCutoff {
	c := &refCutoff{
		off:    off,
		wide:   wide,
		state:  state,
		frozen: newFrozenAPIs(order, state, modcache),
		byPath: map[*load.Package]map[string]*load.Package{},
		logf:   logf,
	}
	c.hasCachedImporter = sync.OnceValue(func() map[*load.Package]bool {
		m := map[*load.Package]bool{}
		for _, p := range order {
			if state[p].entry != nil {
				for _, d := range deps(p) {
					m[d] = true
				}
			}
		}
		return m
	})
	std := sync.OnceValue(func() map[string]bool {
		m := map[string]bool{}
		for _, p := range order {
			if p.Standard {
				m[p.PkgPath] = true
			}
		}
		return m
	})
	c.objects = newObjectHasher(func(p *types.Package) bool { return std()[p.Path()] })
	c.objects.fixed = c.frozen.module
	c.objects.facts = func(p *types.Package) cache.Key {
		if d, ok := c.placed.Load(p); ok {
			return c.state[d.(*load.Package)].digest
		}
		// Not reached through the imports of a settled package. No case is
		// known; a hash that never repeats has the importer checked again.
		c.logf("facts of %s: package not found in the graph", p.Path())
		var k cache.Key
		_, _ = rand.Read(k[:])
		return k
	}
	return c
}

// records reports whether p's check records what it refers to.
func (c *refCutoff) records(p *load.Package) bool {
	_, ok := c.frozen.key(p)
	return !ok
}

// finish takes what a computed package's check gives the cutoff, as soon as
// the package is done: the parts of its API hash that need nothing from
// other packages, and its references. settle does the rest.
func (c *refCutoff) finish(p *load.Package, f driver.Finished) {
	st, u := c.state[p], f.Unit
	if k, ok := c.frozen.key(p); ok {
		st.api = k
		return
	}
	// An importer of a package that failed to parse or check, or that
	// imports one that did, skips the analyzers that need sound
	// dependencies: that counts as API.
	st.broken = u.Types == nil || len(u.ParseErrors) > 0 || u.DepErrors
	if u.Types == nil {
		return
	}
	st.checked = true
	st.typeErrors = len(u.TypeErrors)+len(u.MissingTypes) > 0
	st.api, st.foreignTypes = apiHash(u.Types, c.objects, c.wide)
	for _, tn := range st.foreignTypes {
		c.objects.prepare(tn)
	}
	st.used, st.dot, st.imports, st.reused = f.Refers, f.DotImports, u.Types.Imports(), f.Reused
}

// settle completes the API hash of a computed package once its
// dependencies are settled, since the types it names of theirs are hashed
// with their facts, and keeps its types when an importer may ask for them.
func (c *refCutoff) settle(p *load.Package, f driver.Finished) {
	st, u := c.state[p], f.Unit
	if !st.checked || !c.records(p) {
		return
	}
	c.place(u.Types, p)
	if f.Bodies != nil {
		c.place(f.Bodies, p)
	}
	st.api = deepAPI(st.api, st.foreignTypes, c.objects)
	st.foreignTypes = nil
	if st.broken {
		st.api = cache.NewHasher("broken").Key(st.api).Sum()
	}
	if c.wide {
		c.widen(p)
	}
	// An importer with an entry asks for the types of a dependency whose
	// API changed.
	if (st.entry == nil || st.entry.API != st.api) && c.hasCachedImporter()[p] {
		st.types = u.Types
	}
}

// place records which package of the graph t, the types of p, and all it
// imports are. A path is not enough: a test variant has its package's.
func (c *refCutoff) place(t *types.Package, p *load.Package) {
	if _, done := c.placed.LoadOrStore(t, p); done || p.Standard {
		return
	}
	for _, ip := range t.Imports() {
		for _, d := range p.Imports {
			if d.PkgPath == ip.Path() {
				c.place(ip, d)
				break
			}
		}
	}
}

// widen adds to the API of a computed package what it imports, and the APIs
// and facts of its dependencies, when a Go rule may follow them.
func (c *refCutoff) widen(p *load.Package) {
	h := cache.NewHasher("wideapi").Key(c.state[p].api)
	for _, path := range slices.Sorted(slices.Values(p.SrcImports)) {
		h.String(path)
	}
	for _, d := range depRefs(p, c.state) {
		h.String(d.ID).Key(d.API).Key(d.FactsDigest)
	}
	c.state[p].api = h.Sum()
}

// pendingRefs is a package's references, grouped by dependency, with the
// hashes left to fill off the wave's lock.
type pendingRefs struct {
	rs   *refSet
	objs [][]types.Object
	pkgs []*types.Package
}

// refsOf groups what a package computed in this run refers to by
// dependency, or returns nil when it refers to a package it cannot place.
func (c *refCutoff) refsOf(p *load.Package) *pendingRefs {
	st := c.state[p]
	// A name the source fails to resolve is in no record, so a package
	// with errors keeps its entry only while every API it sees holds.
	if c.off || !st.checked || st.broken || st.typeErrors {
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
			if st.reused {
				continue
			}
			return nil
		}
		pr.rs.Dot = append(pr.rs.Dot, d.ID)
	}
	byDep := map[string][]types.Object{}
	depAPI := map[string]cache.Key{}
	for _, obj := range st.used {
		if obj == nil {
			return nil
		}
		path := obj.Pkg().Path()
		if path == "unsafe" || path == "C" { // no package to list, and fixed
			continue
		}
		d := idx[path]
		if d == nil {
			if st.reused {
				continue
			}
			return nil
		}
		if !d.Standard {
			byDep[d.ID] = append(byDep[d.ID], obj)
			depAPI[d.ID] = c.state[d].api
		}
	}
	// An import p refers to nothing of (a blank one) is recorded with no
	// objects: its package's name and whether it is broken still count.
	depPkg := map[string]*types.Package{}
	for _, ip := range st.imports {
		d := idx[ip.Path()]
		if d == nil {
			if ip.Path() == "unsafe" || ip.Path() == "C" {
				continue
			}
			return nil
		}
		if !d.Standard {
			depPkg[d.ID] = ip
			if _, ok := byDep[d.ID]; !ok {
				byDep[d.ID] = nil
				depAPI[d.ID] = c.state[d].api
			}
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
		pkg := depPkg[id]
		if pkg == nil {
			pkg = objs[0].Pkg()
		}
		pr.pkgs = append(pr.pkgs, pkg)
		pr.objs = append(pr.objs, objs)
	}
	return pr
}

// fillRefs hashes the objects of pr and encodes it for pkgEntry.Refs.
func (c *refCutoff) fillRefs(pr *pendingRefs) []byte {
	for i, objs := range pr.objs {
		h := objectsHasher(pr.pkgs[i])
		for _, o := range objs {
			h.String(o.Name()).Key(c.objects.hash(o))
		}
		pr.rs.Deps[i].Hash = h.Sum()
	}
	return encodeRefs(pr.rs)
}

// validThroughRefs reports whether p's entry still holds although the API
// of some dependencies changed: their facts are the same, none is imported
// with a dot, and the objects p refers to in each hash as recorded, by the
// hash recorded under the dependency's API now, or else by its types. On
// success p's entry is to be written again with what holds now.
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
		if ds.broken {
			return false
		}
		k, ok := r.hashUnder(ds.api)
		if !ok && ds.types != nil {
			k, ok = c.objects.hashObjects(ds.types, r.Names)
		}
		if !ok || k != r.Hash {
			if os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
				c.logf("refs %s: objects of %s changed", p.ID, r.Pkg)
			}
			return false
		}
	}
	for i := range rs.Deps {
		if d := byID[rs.Deps[i].Pkg]; d != nil {
			rs.Deps[i].moveTo(c.state[d].api, rs.Deps[i].Hash)
		}
	}
	st.refs = encodeRefs(rs)
	st.rewrite = true
	return true
}
