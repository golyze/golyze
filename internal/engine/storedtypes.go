package engine

import (
	"strings"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/load"
)

// storedTypes is driver.Options.StoredTypes, or nil when a Go rule can look at what export
// data leaves out.
func (c *computation) storedTypes() *driver.StoredTypes {
	if c.store == nil || c.cut.far() || c.cut.follows.Positions {
		return nil
	}
	key := func(p *load.Package) (cache.Key, bool) {
		k, ok := c.cut.frozen.module(p.PkgPath)
		if !ok || c.cut.frozen.modules()[p.PkgPath] != p {
			return cache.Key{}, false
		}
		return cache.NewHasher("types").Key(k).String(p.Dir).Sum(), true
	}
	return &driver.StoredTypes{
		Fixed: func(p *load.Package) bool {
			_, ok := key(p)
			return ok
		},
		Get: func(p *load.Package) ([]byte, []*load.Package, bool) {
			k, ok := key(p)
			if !ok {
				return nil, nil, false
			}
			b, ok := c.store.Get(cache.Types, k)
			if !ok {
				return nil, nil, false
			}
			ids, export, ok := strings.Cut(string(b), "\n\n")
			if !ok {
				return nil, nil, false
			}
			var against []*load.Package
			for id := range strings.FieldsSeq(ids) {
				d := c.cut.byID()[id]
				if d == nil {
					return nil, nil, false
				}
				against = append(against, d)
			}
			return []byte(export), against, true
		},
		Put: func(p *load.Package, export []byte, against []*load.Package) {
			k, ok := key(p)
			if !ok {
				return
			}
			b := make([]byte, 0, len(export)+64*len(against)+2)
			for _, d := range against {
				b = append(append(b, d.ID...), '\n')
			}
			if len(against) == 0 {
				b = append(b, '\n')
			}
			b = append(append(b, '\n'), export...)
			c.writes.Go(func() {
				c.writeSem <- struct{}{}
				defer func() { <-c.writeSem }()
				_ = c.store.Put(cache.Types, k, b) // without them, the next run checks them again
			})
		},
	}
}
