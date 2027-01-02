package engine

import (
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
)

// bodiesRead has the IDs of packages, sorted, and a key of their sources and of those
// of all that they import.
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

// stillRead reports whether the bodies that e comes from are the same.
func (c *refCutoff) stillRead(e *cachedPackage) bool {
	k, ok := c.bodiesKey(e.Bodies.IDs)
	return ok && k == e.Bodies.Key
}

// knowsBodies reports whether stillRead can tell about e. A dependency that only bodies of
// other modules refer to is not in the entries of its importers, which do not wait for it.
func (c *refCutoff) knowsBodies(e *cachedPackage) bool {
	from, ok := c.withIDs(e.Bodies.IDs)
	return !ok || !slices.ContainsFunc(needed(from), func(p *load.Package) bool { return inMain(p) && !c.state[p].decided })
}

func (c *refCutoff) bodiesKey(ids []string) (cache.Key, bool) {
	if len(ids) == 0 {
		return cache.Key{}, true
	}
	from, ok := c.withIDs(ids)
	if !ok {
		return cache.Key{}, false
	}
	return c.hashNeeded(from, true)
}

func (c *refCutoff) withIDs(ids []string) (from []*load.Package, ok bool) {
	for _, id := range ids {
		p := c.byID()[id]
		if p == nil {
			return nil, false
		}
		from = append(from, p)
	}
	return from, true
}

func inMain(p *load.Package) bool { return !p.Standard && p.Module != nil && p.Module.Main }

// sourcesKey is a key of the sources of packages and of those of all that they import.
func (c *refCutoff) sourcesKey(from []*load.Package) (cache.Key, bool) {
	return c.hashNeeded(from, false)
}

// hashNeeded is a key of packages and of all that they import. With settled, one of the
// main module counts by its API and facts, unless the run skipped it and knows neither: an
// answer about another module comes from nothing else of it, and each edit of a package that
// the other module imports would change the key otherwise.
func (c *refCutoff) hashNeeded(from []*load.Package, settled bool) (cache.Key, bool) {
	h := cache.NewHasher("bodies")
	for _, p := range needed(from) {
		st := c.state[p]
		k := st.key
		if p.Standard {
			continue // the key of a run stands for the toolchain
		}
		if settled && inMain(p) && st.surface.API != (cache.Key{}) {
			h.String(p.ID).Key(st.surface.API).Key(st.facts.Digest)
			continue
		}
		if k == (cache.Key{}) {
			return cache.Key{}, false
		}
		h.String(p.ID).Key(k)
	}
	return h.Sum(), true
}
