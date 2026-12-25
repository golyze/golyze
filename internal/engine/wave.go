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
// Roots are filtered before they settle.
type wave struct {
	// finish runs once per package of the wave, as soon as it finished,
	// without the lock.
	finish func(p *load.Package, f driver.Finished)
	// filter runs once per root, under the lock.
	filter func(p *load.Package, f driver.Finished)
	// settle runs once per package, after the packages of the wave it
	// imports, under the lock.
	settle func(p *load.Package, f driver.Finished)

	in     map[*load.Package]bool
	isRoot map[*load.Package]bool

	mu        sync.Mutex
	finished  map[*load.Package]*driver.Finished
	waiting   map[*load.Package]int // imports not yet settled, plus one until it finished
	importers map[*load.Package][]*load.Package
}

func newWave(misses, roots []*load.Package) *wave {
	w := &wave{
		in:        map[*load.Package]bool{},
		finished:  map[*load.Package]*driver.Finished{},
		waiting:   map[*load.Package]int{},
		importers: map[*load.Package][]*load.Package{},
		isRoot:    map[*load.Package]bool{},
	}
	for _, p := range misses {
		w.in[p] = true
		w.waiting[p] = 1
	}
	for _, p := range roots {
		w.isRoot[p] = true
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
	w.finish(p, f)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.finished[p] = &f
	if w.isRoot[p] {
		w.filter(p, f)
	}
	w.release(p)
}

func (w *wave) release(p *load.Package) {
	if w.waiting[p]--; w.waiting[p] > 0 {
		return
	}
	f := w.finished[p]
	w.settle(p, *f)
	delete(w.finished, p)
	f.Release()
	for _, imp := range w.importers[p] {
		w.release(imp)
	}
}
