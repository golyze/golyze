package engine

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"go/types"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/rulescan"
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
	paths             pathIndex
	// byID finds what the Shown of an entry names.
	byID     func() map[string]*load.Package
	declared *declarations
	logf     func(string, ...any)
	// placed maps the packages of the type checks to those of the graph,
	// for the facts their objects are hashed with (place).
	placed sync.Map // *types.Package → *load.Package
	// factsByName has factSet.byObject.
	factsByName sync.Map // *load.Package → map[string]cache.Key
	// off: an enabled check finds objects by name; no references are
	// recorded.
	off bool
	// wide: a Go rule may look at anything a package an importer reaches
	// declares or imports, so its API stands for all of that.
	wide bool
	// follows is what the Go rules can find beyond the references of a package,
	// when their source shows it. Empty when wide, which covers all of it.
	follows rulescan.Follows
	// names holds the names of follows in one string.
	names string
	// moved has the packages that move found.
	moved map[*load.Package]bool
}

// far reports whether a Go rule may go to packages that the source of the
// analyzed one does not refer to, so that all of them have to be there.
func (c *refCutoff) far() bool {
	return c.wide || c.follows.Imports || c.follows.Facts || len(c.follows.Names) > 0
}

func newRefCutoff(order []*load.Package, state map[*load.Package]*pkgState, modcache load.ModCache, off, wide bool, follows rulescan.Follows, declared *declarations, logf func(string, ...any)) *refCutoff {
	c := &refCutoff{
		off:     off,
		wide:    wide,
		follows: follows,
		names:   strings.Join(follows.Names, "\n"),
		state:   state,
		frozen:  newFrozenAPIs(order, state, modcache),
		logf:    logf,
		moved:   map[*load.Package]bool{},

		declared: declared,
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
	c.byID = sync.OnceValue(func() map[string]*load.Package {
		m := map[string]*load.Package{}
		for _, p := range order {
			m[p.ID] = p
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
	if follows.Positions {
		declared.comments = follows.Files
		c.objects.place = declared.at
	}
	c.objects.facts = func(obj types.Object) cache.Key {
		p := obj.Pkg()
		if d, ok := c.placed.Load(p); ok {
			facts := c.state[d.(*load.Package)].facts
			if len(facts.ByObject) == 0 {
				return facts.Digest
			}
			byName, ok := c.factsByName.Load(d)
			if !ok {
				byName, _ = c.factsByName.LoadOrStore(d, facts.byObject())
			}
			if own, ok := byName.(map[string]cache.Key)[obj.Name()]; ok {
				return cache.NewHasher("object facts").Key(facts.Digest).Key(own).Sum()
			}
			return facts.Digest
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

// unsettled is what the check of a package gives the cutoff. The surface and
// the references of the package follow from it once the packages that it
// imports have theirs.
type unsettled struct {
	// typed: it has types that can change, and all that follows.
	typed bool
	// typeErrors: it has type errors or missing types, or reports those of a package
	// that it imports.
	typeErrors bool
	// ownAPI is the hash of the package alone, and foreignTypes the types of
	// other packages that its API names.
	ownAPI       cache.Key
	foreignTypes []*types.TypeName
	findable     []types.Object // what a Go rule looks up by name
	withFacts    []types.Object // see driver.Finished.FactObjects
	// What its checked source refers to in its dependencies.
	used    []types.Object
	dot     []string
	reused  bool // see driver.Finished.Reused
	imports []*types.Package
}

// finish takes what it needs of a computed package as soon as the package is
// done, and nothing from other packages. settle does the rest.
func (c *refCutoff) finish(p *load.Package, f driver.Finished) unsettled {
	u := f.Unit
	c.state[p].wrong = u.TypeErrorPassedOn()
	if !c.records(p) {
		return unsettled{}
	}
	// An importer of a package that failed to parse or check, or that
	// imports one that did, skips the analyzers that need sound
	// dependencies: that counts as API.
	c.state[p].broken = u.Types == nil || len(u.ParseErrors) > 0 || u.DepErrors
	if u.Types == nil {
		return unsettled{}
	}
	out := unsettled{typed: true, typeErrors: len(u.TypeErrors)+len(u.MissingTypes) > 0 || u.ImportsTypeError(), used: f.Refers, dot: f.DotImports, reused: f.Reused, imports: u.Types.Imports()}
	out.ownAPI, out.foreignTypes = apiHash(u.Types, c.objects, c.wide)
	for _, tn := range out.foreignTypes {
		c.objects.prepare(tn)
	}
	if c.names != "" {
		scope := u.Types.Scope()
		for _, name := range scope.Names() {
			if strings.Contains(c.names, name) {
				obj := scope.Lookup(name)
				c.objects.prepare(obj)
				out.findable = append(out.findable, obj)
			}
		}
	}
	if c.follows.Facts {
		for _, obj := range f.FactObjects {
			c.objects.prepare(obj)
		}
		out.withFacts = f.FactObjects
	}
	return out
}

// settle returns the surface of a computed package once its dependencies have
// theirs, since the types it names of theirs are hashed with their facts. It
// keeps the types of the package when an importer may ask for them.
func (c *refCutoff) settle(p *load.Package, f driver.Finished, own unsettled) surface {
	if k, ok := c.frozen.key(p); ok {
		return surface{API: k}
	}
	if !own.typed {
		return surface{}
	}
	st, u := c.state[p], f.Unit
	c.place(u.Types, p)
	if f.Bodies != nil {
		c.place(f.Bodies, p)
	}
	out := surface{API: deepAPI(own.ownAPI, own.foreignTypes, c.objects)}
	if len(st.facts.ByObject) > 0 {
		out.API = cache.NewHasher("object facts").Key(out.API).String(string(st.facts.ByObject)).Sum()
	}
	if st.broken {
		out.API = cache.NewHasher("broken").Key(out.API).Sum()
	}
	if st.wrong != "" {
		out.API = cache.NewHasher("type error").Key(out.API).String(st.wrong).Sum()
	}
	if c.wide {
		out.API = c.widen(p, out.API)
	}
	if out.Beyond = c.look(p, own); out.Beyond != nil {
		out.FactsBeyond = cache.NewHasher("facts").Key(st.facts.Digest).String(string(out.Beyond)).Sum()
	}
	// An importer with an entry asks for the types of a dependency whose
	// API changed.
	if (st.entry == nil || st.entry.Surface.API != out.API) && c.hasCachedImporter()[p] {
		st.types = u.Types
	}
	return out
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

// look returns what stands for all that a Go rule can find in p, and in the
// packages it imports, beyond the references of an importer: the objects with a
// name that the rules look up, the imports and the facts. Nothing about a
// frozen package can change without its API hash.
func (c *refCutoff) look(p *load.Package, own unsettled) []byte {
	st := c.state[p]
	if c.wide || !c.far() {
		return nil
	}
	h := cache.NewHasher("beyond")
	for _, obj := range own.findable {
		h.String(obj.Name()).Key(c.objects.hash(obj))
	}
	if c.follows.Imports {
		h.String(p.PkgPath).String(p.Name)
		if p.Module != nil {
			h.String(p.Module.GoVersion)
		}
		for _, path := range slices.Sorted(slices.Values(p.SrcImports)) {
			h.String(path)
		}
	}
	if c.follows.Facts {
		h.Key(st.facts.Digest)
		// Listing the facts gives their objects too. Two of them can have the
		// same name, so the hashes give the order.
		keys := make([]cache.Key, len(own.withFacts))
		for i, obj := range own.withFacts {
			keys[i] = c.objects.hash(obj)
		}
		slices.SortFunc(keys, func(a, b cache.Key) int { return bytes.Compare(a[:], b[:]) })
		for _, k := range keys {
			h.Key(k)
		}
	}
	for _, d := range slices.SortedFunc(slices.Values(st.depList(p)), func(a, b *load.Package) int { return strings.Compare(a.ID, b.ID) }) {
		h.String(d.ID).String(string(c.state[d].surface.Beyond))
		if k, ok := c.frozen.key(d); ok {
			h.Key(k)
		}
	}
	k := h.Sum()
	return k[:]
}

// widen adds to the API of a computed package what it imports, and the APIs
// and facts of its dependencies, when a Go rule may follow them.
func (c *refCutoff) widen(p *load.Package, api cache.Key) cache.Key {
	h := cache.NewHasher("wideapi").Key(api)
	for _, path := range slices.Sorted(slices.Values(p.SrcImports)) {
		h.String(path)
	}
	for _, d := range depRefs(p, c.state) {
		h.String(d.ID).Key(d.API).Key(d.FactsDigest)
	}
	return h.Sum()
}

// importersOf marks and returns the packages that a wave of misses leaves no
// entry for: those that import, directly or not, one whose dependencies
// changed. The API of that one stands for theirs (widen), so it changes for
// certain. To find that out wave by wave, each wave would check again what the
// packages of the one before import.
func (c *refCutoff) importersOf(misses, order []*load.Package) []*load.Package {
	changed := map[*load.Package]bool{}
	for _, p := range misses {
		if e := c.state[p].entry; e != nil && c.records(p) {
			changed[p] = !valid(e, depRefs(p, c.state))
		}
	}
	var out []*load.Package
	for _, p := range order {
		st := c.state[p]
		if st.decided || st.miss || !slices.ContainsFunc(st.depList(p), func(d *load.Package) bool { return changed[d] }) {
			continue
		}
		st.miss, changed[p] = true, c.records(p)
		out = append(out, p)
	}
	return out
}

// pendingRefs is a package's references, grouped by dependency, with the
// hashes left to fill off the wave's lock.
type pendingRefs struct {
	rs   *refSet
	objs [][]types.Object
	pkgs []*types.Package
}

// pathIndex has the packages that one package can refer to, by path. Kept for
// every package of a large graph, such maps took more memory than its sources, and
// they are needed only while the package is settled.
type pathIndex struct {
	of     *load.Package
	byPath map[string]*load.Package
}

// pathsOf returns the packages that p can refer to, by path. The map holds until
// the next call for another package.
func (c *refCutoff) pathsOf(p *load.Package) map[string]*load.Package {
	if c.paths.of != p {
		if c.paths.byPath == nil {
			c.paths.byPath = map[string]*load.Package{}
		}
		clear(c.paths.byPath)
		addPkgsByPath(c.paths.byPath, p)
		c.paths.of = p
	}
	return c.paths.byPath
}

// shown returns the declarations in dependencies of p that a finding of a Go
// rule may show the line of: p refers to them, and the number is in a finding.
func (c *refCutoff) shown(p *load.Package, u *check.Unit, issues []report.Issue, unshown []Unshown) []shownDeclaration {
	if !c.follows.Positions {
		return nil
	}
	lines := linesShown(issues, unshown)
	if len(lines) == 0 {
		return nil
	}
	found, seen := map[shownDeclaration]bool{}, map[types.Object]bool{}
	for _, obj := range u.Info.Uses {
		if obj.Pkg() == nil || obj.Pkg() == u.Types || seen[obj] {
			continue
		}
		seen[obj] = true
		d := c.pathsOf(p)[obj.Pkg().Path()]
		if d == nil || !c.records(d) {
			continue
		}
		if s, ok := c.declared.shown(obj, lines); ok {
			s.Pkg = d.ID
			found[s] = true
		}
	}
	return slices.SortedFunc(maps.Keys(found), func(a, b shownDeclaration) int {
		return cmp.Or(strings.Compare(a.Pkg, b.Pkg), strings.Compare(a.File, b.File), a.Line-b.Line)
	})
}

// stillShown reports whether the files of the declarations that e shows the
// lines of are the same up to those lines.
func (c *refCutoff) stillShown(e *cachedPackage) bool {
	for _, s := range e.Shown {
		if d := c.byID()[s.Pkg]; d == nil || !c.declared.still(d.Dir, s) {
			return false
		}
	}
	return true
}

// refsOf groups what a package computed in this run refers to by
// dependency, or returns nil when it refers to a package it cannot place.
func (c *refCutoff) refsOf(p *load.Package, own unsettled) *pendingRefs {
	// A name the source fails to resolve is in no record, so a package
	// with errors keeps its entry only while every API it sees holds.
	if c.off || !own.typed || c.state[p].broken || own.typeErrors {
		return nil
	}
	idx := c.pathsOf(p)
	pr := &pendingRefs{rs: &refSet{}}
	for _, path := range own.dot {
		d := idx[path]
		if d == nil {
			if own.reused {
				continue
			}
			return nil
		}
		pr.rs.Dot = append(pr.rs.Dot, d.ID)
	}
	byDep := map[string][]types.Object{}
	depAPI := map[string]cache.Key{}
	for _, obj := range own.used {
		if obj == nil {
			return nil
		}
		path := obj.Pkg().Path()
		if path == "unsafe" || path == "C" { // no package to list, and fixed
			continue
		}
		d := idx[path]
		if d == nil {
			if own.reused {
				continue
			}
			return nil
		}
		if !d.Standard {
			// What only the tests of a reused package refer to is not below its types.
			c.place(obj.Pkg(), d)
			byDep[d.ID] = append(byDep[d.ID], obj)
			depAPI[d.ID] = c.state[d].surface.API
		}
	}
	// An import p refers to nothing of (a blank one) is recorded with no
	// objects: its package's name and whether it is broken still count.
	depPkg := map[string]*types.Package{}
	for _, ip := range own.imports {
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
				depAPI[d.ID] = c.state[d].surface.API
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

// missesFor reports whether p's entry cannot hold whatever its undecided dependencies turn
// out to be, as something that it depends on changed in one that this run computes. In one
// that has an entry for its new source, the change may be known, and p have an entry
// for it too (computation.bringBack).
func (c *refCutoff) missesFor(p *load.Package) bool {
	e := c.state[p].entry
	if e == nil {
		return false
	}
	var rs *refSet
	for _, d := range c.state[p].depList(p) {
		ds := c.state[d]
		i := slices.IndexFunc(e.Deps, func(r depRef) bool { return r.ID == d.ID })
		if !ds.miss || i < 0 {
			continue
		}
		if c.moved[d] || ds.decided && depRefOf(d, ds).FactsDigest != e.Deps[i].FactsDigest {
			return true
		}
		api, fixed := c.frozen.key(d)
		if !fixed {
			api = ds.surface.API
		}
		if !fixed && !ds.decided || api == e.Deps[i].API {
			continue
		}
		if len(e.Refs) == 0 {
			return true
		}
		if rs == nil {
			if rs = decodeRefs(e.Refs); rs == nil {
				return true
			}
		}
		for _, r := range rs.Deps {
			if r.Pkg != d.ID {
				continue
			}
			if k, ok := r.hashUnder(api); ok && k == r.Hash {
				continue
			}
			if fixed {
				return true // the hash of each object has the one of the package
			}
			if ds.types == nil {
				continue
			}
			if k, ok := c.objects.hashObjects(ds.types, r.Names); !ok || k != r.Hash {
				return true
			}
		}
	}
	return false
}

// move notes whether what stands for p beyond its references (look) changes for certain now
// that p is computed: it has the same of each dependency.
func (c *refCutoff) move(p *load.Package) {
	e := c.state[p].entry
	if e == nil || c.wide || !c.far() || !c.records(p) {
		return
	}
	c.moved[p] = slices.ContainsFunc(c.state[p].depList(p), func(d *load.Package) bool {
		k, ok := c.frozen.key(d)
		return c.moved[d] || ok && slices.ContainsFunc(e.Deps, func(r depRef) bool { return r.ID == d.ID && r.API != k })
	})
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
		if ds.broken || ds.wrong != "" {
			return false
		}
		k, ok := r.hashUnder(ds.surface.API)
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
			rs.Deps[i].moveTo(c.state[d].surface.API, rs.Deps[i].Hash)
		}
	}
	st.refs = encodeRefs(rs)
	st.rewrite = true
	return true
}
