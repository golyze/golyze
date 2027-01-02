package driver

import (
	"bytes"
	"errors"
	"go/types"
	"strings"
	"sync"
	"time"

	"golang.org/x/tools/go/gcexportdata"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

var errUnstored = errors.New("refers to a package without types")

// StoredTypes keeps the types of packages of other modules between runs. A run on a few
// packages would otherwise parse and check most of what they import again.
type StoredTypes struct {
	// Fixed reports whether the types of a package cannot change, nor those of what it
	// imports, and no other package of the graph has its path.
	Fixed func(p *load.Package) bool
	// Get returns what Put was given: export data after a line with the names of
	// declaredAsError, or nothing, and the imports that the package was checked against.
	Get func(p *load.Package) (export []byte, against []*load.Package, ok bool)
	Put func(p *load.Package, export []byte, against []*load.Package)
}

// mayBeStored reports whether n is there for its types alone, and these are fixed.
func (e *execution) mayBeStored(n *node) bool {
	p := n.unit.Pkg
	return e.o.StoredTypes != nil && !p.Standard && !p.Cgo && !n.root && n.of == nil && n.source == nil &&
		len(n.run) == 0 && n.unit.Mode == check.ModeAPI && e.o.StoredTypes.Fixed(p)
}

// readStored looks for the types of n from an earlier run.
func (e *execution) readStored(n *node) bool {
	if !n.prunable || n.again || !e.mayBeStored(n) {
		return false
	}
	export, against, ok := e.o.StoredTypes.Get(n.unit.Pkg)
	if n.known = ok; !ok || len(export) == 0 {
		return false
	}
	n.exported, n.kept, n.pruned = export, against, true
	return true
}

// useStored gives n the types that readStored found. It reports false when they refer to a
// package that is not there, and n has to be checked.
func (e *execution) useStored(n *node, find func(*load.Package) *node) bool {
	p := n.unit.Pkg
	e.std.Lock()
	asError, export, _ := bytes.Cut(n.exported, []byte("\n"))
	pkg, err := gcexportdata.Read(bytes.NewReader(export), e.o.Fset, e.std.types, p.PkgPath)
	n.exported = nil
	if err == nil {
		for _, d := range pkg.Imports() {
			// Export data declares what it refers to in a package that has no types yet.
			// That of the standard library is read into those objects later.
			if host, _, _ := strings.Cut(d.Path(), "/"); strings.Contains(host, ".") && !d.Complete() {
				err = errUnstored
				delete(e.std.types, d.Path())
			}
		}
	}
	if err != nil {
		delete(e.std.types, p.PkgPath)
	} else {
		pkg.SetImports(e.importsOf(p, find))
		restoreErrors(pkg, strings.Fields(string(asError)))
	}
	e.std.Unlock()
	if err != nil {
		check.Parse(e.copts, n.unit)
		return false
	}
	n.unit.Types, n.stored = pkg, true
	return true
}

var errorType = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// declaredAsError returns the names of the types of pkg that are declared as error, as in
// "type E error". They have the interface of error itself, of which export data makes a
// copy, and deepequalerrors, which compares the pointers, would report less than in a run
// that checks the source.
func declaredAsError(pkg *types.Package) (names []string) {
	for _, name := range pkg.Scope().Names() {
		if obj, ok := pkg.Scope().Lookup(name).(*types.TypeName); ok && !obj.IsAlias() && obj.Type().Underlying() == errorType {
			names = append(names, name)
		}
	}
	return names
}

// restoreErrors gives the types that declaredAsError found the interface of error again.
func restoreErrors(pkg *types.Package, names []string) {
	for _, name := range names {
		// Export data leaves out a type that importers cannot refer to.
		if obj := pkg.Scope().Lookup(name); obj != nil {
			obj.Type().(*types.Named).SetUnderlying(errorType)
		}
	}
}

// keepFor is how long a run spends on encoding types. After a change of much of a module
// the rest is left to later runs.
const keepFor = 100 * time.Millisecond

// keepTypes stores the types that the run had to check again: those of packages whose facts
// an earlier run left. A run without a cache has none, and does not wait for this.
//
// Export data has everything that a package refers to in others, transitively. When that is
// more than the source of the package, only the fact that it is too much is stored. Reading
// such data saves little, and on tailscale they were 146 of 162 MB.
func (e *execution) keepTypes() {
	if e.o.StoredTypes == nil {
		return
	}
	var wg sync.WaitGroup
	start := time.Now()
	free := make(chan struct{}, max(1, e.procs))
	for _, p := range e.order {
		n := e.nodes[p]
		u := n.unit
		if !n.hasGiven || n.known || !n.pruned || n.skipped || u.Types == nil || !e.mayBeStored(n) ||
			len(u.ParseErrors)+len(u.TypeErrors)+len(u.MissingTypes) > 0 || u.DepErrors || u.ImportsTypeError() {
			continue
		}
		wg.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()
			if time.Since(start) > keepFor {
				return
			}
			var b bytes.Buffer
			b.WriteString(strings.Join(declaredAsError(u.Types), " ") + "\n")
			if gcexportdata.Write(&b, e.o.Fset, u.Types) != nil {
				return
			}
			if b.Len() > sourceSize(p, e.g.Sources) {
				b.Reset()
			}
			e.o.StoredTypes.Put(p, b.Bytes(), n.kept)
		})
	}
	wg.Wait()
}

// withBodies returns the node of a package to read function bodies of. Stored types lack
// what importers cannot refer to, which the bodies do.
func (d *onDemand) withBodies(on *node) *node {
	if !on.stored {
		return on
	}
	return d.checkAgain(on)
}

// sameFunc finds fn, of the types of one node of a package, in those of another.
func (d *onDemand) sameFunc(on *node, fn *types.Func) *types.Func {
	if fn = fn.Origin(); fn.Pkg() == on.unit.Types {
		return fn
	}
	from := d.o.Fset.File(fn.Pos())
	if from == nil {
		return nil
	}
	for _, o := range on.functions().named[fn.Name()] {
		if f := d.o.Fset.File(o.Pos()); f != nil && f.Name() == from.Name() && f.Offset(o.Pos()) == from.Offset(fn.Pos()) {
			return o
		}
	}
	return nil
}
