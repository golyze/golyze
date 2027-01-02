package engine

import (
	"sync"

	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/load"
)

// wave settles the packages one driver run computes as they finish, so
// their cache entries are written while other packages are still
// analyzed. A package is settled once it finished and every package of the
// wave it imports is settled, since its entry records their API and facts.
type wave struct {
	c *computation

	in map[*load.Package]bool

	mu        sync.Mutex
	reported  map[*load.Package]reported
	waiting   map[*load.Package]int // imports not yet settled, plus one until it finished
	importers map[*load.Package][]*load.Package
}

// finished is a package that the driver is done with.
type finished struct {
	driver.Finished
	unsettled
	suppressions *suppressions // of a root; they hold its syntax
}

// reported is a package that waits for those it imports to settle.
type reported struct {
	finished
	outcome
}

func newWave(misses []*load.Package, c *computation) *wave {
	w := &wave{
		c:         c,
		in:        map[*load.Package]bool{},
		reported:  map[*load.Package]reported{},
		waiting:   map[*load.Package]int{},
		importers: map[*load.Package][]*load.Package{},
	}
	for _, p := range misses {
		w.in[p] = true
		w.waiting[p] = 1
	}
	for _, p := range misses {
		for _, d := range deps(p) {
			if w.in[d] {
				w.waiting[p]++
				w.importers[d] = append(w.importers[d], p)
			}
		}
	}
	return w
}

// done takes driver.Options.Finished calls; packages outside the wave
// (dependencies with known facts) are ignored.
func (w *wave) done(f driver.Finished) {
	p := f.Unit.Pkg
	if !w.in[p] {
		return
	}
	own := w.c.finish(p, f)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reported[p] = reported{own, w.c.report(p, own)}
	// What p asked about can be in no import of p that the wave knows of.
	_, below := fromOthers(f.Asked)
	for _, d := range below {
		if w.waiting[d] > 0 {
			w.waiting[p]++
			w.importers[d] = append(w.importers[d], p)
		}
	}
	w.release(p)
}

func (w *wave) release(p *load.Package) {
	if w.waiting[p]--; w.waiting[p] > 0 {
		return
	}
	r := w.reported[p]
	w.c.settle(p, r.finished, r.outcome)
	delete(w.reported, p)
	r.Release()
	for _, imp := range w.importers[p] {
		w.release(imp)
	}
}
