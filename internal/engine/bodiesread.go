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

func (c *refCutoff) bodiesKey(ids []string) (cache.Key, bool) {
	if len(ids) == 0 {
		return cache.Key{}, true
	}
	var from []*load.Package
	for _, id := range ids {
		p := c.byID()[id]
		if p == nil {
			return cache.Key{}, false
		}
		from = append(from, p)
	}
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
