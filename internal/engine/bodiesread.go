package engine

import (
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
)

// bodiesRead has the IDs of packages, sorted, and a key of what the facts about their
// functions depend on.
type bodiesRead struct {
	IDs []string
	Key cache.Key
}

func (b bodiesRead) encode() []byte {
	if len(b.IDs) == 0 {
		return nil
	}
	return append(slices.Clone(b.Key[:]), strings.Join(b.IDs, "\n")...)
}

func (b *bodiesRead) decode(from []byte) bool {
	if len(from) == 0 {
		return true
	}
	if len(from) <= len(b.Key) {
		return false
	}
	b.IDs = strings.Split(string(from[copy(b.Key[:], from):]), "\n")
	return true
}

// answers is driver.Options.Answers.
func (c *computation) answers(p *load.Package) []byte {
	k, ok := c.cut.sourcesKey([]*load.Package{p})
	if !ok {
		return nil
	}
	b, _ := c.store.Get(cache.Answers, k)
	return b
}

// keepAnswers is driver.Options.KeepAnswers. Unlike other entries, one with the same key
// can have more or fewer answers, and of runs at the same time the last one's stay.
func (c *computation) keepAnswers(p *load.Package, answers []byte) {
	k, ok := c.cut.sourcesKey([]*load.Package{p})
	if !ok {
		return
	}
	c.ft.verify(hashedFiles(p, c.g, c.goModInKey), nil)
	c.writes.Go(func() {
		c.writeSem <- struct{}{}
		defer func() { <-c.writeSem }()
		if !c.ft.changedFor(p, c.g, c.goModInKey) {
			_ = c.store.Put(cache.Answers, k, answers) // without them, the next run finds them again
		}
	})
}

// bodies is what an entry of a package has to record that read bodies of asked. It
// reports false when their sources have no key.
func (c *refCutoff) bodies(asked []*load.Package) (b bodiesRead, ok bool) {
	for _, p := range asked {
		if c.records(p) {
			b.IDs = append(b.IDs, p.ID)
		}
	}
	slices.Sort(b.IDs)
	b.Key, ok = c.bodiesKey(b.IDs)
	return b, ok
}

// stillRead reports whether the bodies that e, an entry of p, comes from are the same.
func (c *refCutoff) stillRead(p *load.Package, e *cachedPackage) bool {
	if _, ok := c.ownBelow(p, e); !ok {
		return false
	}
	k, ok := c.bodiesKey(e.Bodies.IDs)
	return ok && k == e.Bodies.Key
}

// bodiesKey covers the sources of the packages and of those that they import, down to
// those of the main module. A package of another module can import these, and then an edit
// of any file would change their sources. Nobody reads their bodies through it, so
// their API and facts stand for them, as in the entry of an importer.
func (c *refCutoff) bodiesKey(ids []string) (cache.Key, bool) {
	if len(ids) == 0 {
		return cache.Key{}, true
	}
	from, ok := c.packages(ids)
	if !ok {
		return cache.Key{}, false
	}
	h := cache.NewHasher("bodies read")
	others, own := fromOthers(from)
	for _, p := range others {
		k := c.state[p].key
		if k == (cache.Key{}) {
			return cache.Key{}, false
		}
		h.String(p.ID).Key(k)
	}
	for _, p := range own {
		ref := depRefOf(p, c.state[p])
		if ref.API == (cache.Key{}) { // nothing but these bodies refers to it
			k, ok := c.sourcesKey([]*load.Package{p})
			if !ok {
				return cache.Key{}, false
			}
			ref.API = k
		}
		h.String(p.ID).Key(ref.API).Key(ref.FactsDigest)
	}
	return h.Sum(), true
}

// readable reports whether all is decided that stillRead looks at.
func (c *refCutoff) readable(p *load.Package, e *cachedPackage) bool {
	own, _ := c.ownBelow(p, e)
	return !slices.ContainsFunc(own, func(d *load.Package) bool { return !c.state[d].decided })
}

// ownBelow returns the packages of the main module that the bodies which e, an entry of p,
// comes from can refer to. It reports false when e does not hold, since p no longer imports
// the packages of those bodies. To wait for what these import could then be to wait for an
// importer of p, for good.
func (c *refCutoff) ownBelow(p *load.Package, e *cachedPackage) (own []*load.Package, ok bool) {
	from, ok := c.packages(e.Bodies.IDs)
	if !ok {
		return nil, false
	}
	if _, own = fromOthers(from); len(own) == 0 {
		return nil, true // nothing to wait for
	}
	below := map[*load.Package]bool{}
	for _, d := range needed([]*load.Package{p}) {
		below[d] = true
	}
	if slices.ContainsFunc(from, func(d *load.Package) bool { return !below[d] }) {
		return nil, false
	}
	return own, true
}

func (c *refCutoff) packages(ids []string) (out []*load.Package, ok bool) {
	for _, id := range ids {
		p := c.byID()[id]
		if p == nil {
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}

// fromOthers lists packages of other modules with those that they import, and apart the
// ones of the main module that these import, without what is below them. The standard
// library is in neither: the key of a run stands for the toolchain.
func fromOthers(from []*load.Package) (others, own []*load.Package) {
	seen := map[*load.Package]bool{}
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		if seen[p] || p.Standard || p.IsTestMain() {
			return
		}
		seen[p] = true
		if p.Module != nil && p.Module.Main {
			own = append(own, p)
			return
		}
		others = append(others, p)
		for _, d := range p.Imports {
			visit(d)
		}
	}
	for _, p := range from {
		visit(p)
	}
	return others, own
}

// sourcesKey is a key of the sources of packages and of those of all that they import.
func (c *refCutoff) sourcesKey(from []*load.Package) (cache.Key, bool) {
	h := cache.NewHasher("bodies")
	for _, p := range needed(from) {
		k := c.state[p].key
		if p.Standard {
			continue // the key of a run stands for the toolchain
		}
		if k == (cache.Key{}) {
			return cache.Key{}, false
		}
		h.String(p.ID).Key(k)
	}
	return h.Sum(), true
}
