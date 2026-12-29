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
	// finish runs once per package of the wave, as soon as it finished,
	// without the lock.
	finish func(p *load.Package, f driver.Finished) finished
	// report runs once per package, before it settles, under the lock.
	report func(p *load.Package, f finished) outcome
	// settle runs once per package, after the packages of the wave it
	// imports, under the lock.
	settle func(p *load.Package, f finished, o outcome)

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

func newWave(misses []*load.Package) *wave {
	w := &wave{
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
	own := w.finish(p, f)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reported[p] = reported{own, w.report(p, own)}
	w.release(p)
}

func (w *wave) release(p *load.Package) {
	if w.waiting[p]--; w.waiting[p] > 0 {
		return
	}
	r := w.reported[p]
	w.settle(p, r.finished, r.outcome)
	delete(w.reported, p)
	r.Release()
	for _, imp := range w.importers[p] {
		w.release(imp)
	}
}
