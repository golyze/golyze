package driver

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"reflect"
	"slices"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/gcexportdata"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// execution is a run in progress: which analyzers run on which packages, the nodes and
// tasks for that, and what they found.
type execution struct {
	g     *load.Graph
	o     Options
	copts check.Options

	exact     *exactCopies
	withFacts []*analysis.Analyzer       // those with facts and what they require
	listsPure bool                       // see listsPure
	alone     map[*analysis.Analyzer]int // to its group
	owners    map[factOwner]*analysis.Analyzer
	enabled   map[*analysis.Analyzer]bool
	// facts is for every package that is imported, but for those where lean will do.
	facts, lean *factPlan
	bodyPlan    *bodyPlan
	plan        *workPlan // with Options.Timer
	copied      rerunCopies

	// rootRun are the analyzers for the roots, each with its copy in copies after it.
	rootRun  []*analysis.Analyzer
	copies   map[*analysis.Analyzer]*analysis.Analyzer
	copyOf   map[*analysis.Analyzer]*analysis.Analyzer
	local    map[*analysis.Analyzer]bool
	ofRules  map[*analysis.Analyzer]bool // see node
	selected map[*Selection][]*analysis.Analyzer

	roots     map[*load.Package]bool
	nodes     map[*load.Package]*node
	order     []*load.Package // each after what it imports
	importers map[*load.Package][]*load.Package
	reuse     reusable
	height    map[*load.Package]int
	byTypes   sync.Map // *types.Package -> *node, filled as packages are checked

	tasks []*task
	// actionTasks holds the analyzer tasks of the first run, then those of
	// each rerun.
	actionTasks [][]*task
	behind      *factRuns
	slow        *slowRuns
	start       time.Time

	procs int

	std struct {
		sync.Mutex
		types map[string]*types.Package
	}

	demand *onDemand
	lateMu sync.Mutex
	// late has the packages that only bodies refer to, which were left out.
	late map[*load.Package]*node

	mu  sync.Mutex // of what follows
	res *Result
	// unshared: some facts could not be encoded, reported once the run is over.
	unshared bool
}

// newExecution plans which analyzers run on which kind of package.
func newExecution(g *load.Graph, o Options) *execution {
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	e := &execution{
		g: g, o: o,
		copts:       check.Options{Fset: o.Fset, GoRoot: g.GoEnv["GOROOT"], Toolchain: g.Toolchain, Sizes: o.Sizes, Preparse: o.Preparse, Refers: o.Refers},
		exact:       newExactCopies(nil),
		owners:      map[factOwner]*analysis.Analyzer{},
		enabled:     map[*analysis.Analyzer]bool{},
		copyOf:      map[*analysis.Analyzer]*analysis.Analyzer{},
		local:       map[*analysis.Analyzer]bool{},
		ofRules:     map[*analysis.Analyzer]bool{},
		selected:    map[*Selection][]*analysis.Analyzer{},
		roots:       map[*load.Package]bool{},
		nodes:       map[*load.Package]*node{},
		reuse:       newReusable(o.Roots, slices.Concat(o.Compute, o.Maybe), g.Sources),
		actionTasks: make([][]*task, len(o.Reruns)+1),
		slow:        &slowRuns{after: o.SlowAfter, report: o.Slow},
		late:        map[*load.Package]*node{},
		res:         &Result{Units: map[*load.Package]*check.Unit{}, Spent: map[[2]string]time.Duration{}},
	}
	e.std.types = map[string]*types.Package{}
	e.copts.ReadFile = e.readSource
	for _, a := range Closure(o.GoRules) {
		e.ofRules[a] = true
	}
	if !o.FactsOnly { // which runs every analyzer with facts on every package
		e.exact = newExactCopies(o.Analyzers)
	}
	all := e.exact.closure(o.Analyzers)
	e.withFacts = e.exact.closure(factsAmong(all))
	e.listsPure = listsPure(all)
	if o.FactsOnly {
		all = e.withFacts
	}
	e.alone = aloneGroups(o.Alone, e.exact, all)
	registerFacts(e.withFacts)
	for _, a := range e.withFacts {
		for _, f := range a.FactTypes {
			e.owners[factOwner{a.Name, reflect.TypeOf(f)}] = a
		}
	}
	for _, r := range o.Roots {
		e.roots[r] = true
	}
	e.planFacts()
	e.planRoots(all)
	if o.Timer != nil {
		e.plan = newWorkPlan(o.Timer, e.exact, o.Analyzers)
	}
	e.copied = newRerunCopies(o)
	for _, a := range o.Analyzers {
		e.enabled[a] = true
	}
	for c, rc := range e.copied.byCopy {
		e.enabled[c] = e.enabled[rc.orig]
	}
	e.demand = &onDemand{o: o, copts: e.copts, exact: e.exact}
	return e
}

// planFacts decides what runs on packages for their facts alone.
func (e *execution) planFacts() {
	e.facts = planFacts(e.exact, e.withFacts, e.o.Shipped)
	e.bodyPlan = planBodies(e.exact, e.withFacts)
	if !e.o.FactsOnly { // whose facts are read without onDemand
		e.lean = planLean(e.exact, e.withFacts, e.o.Shipped)
	}
}

// factsOf returns the plan for a package that is imported.
func (e *execution) factsOf(p *load.Package) *factPlan {
	if e.lean != nil && !inMainModule(p) && !e.lean.imported(p) {
		return e.lean
	}
	return e.facts
}

// planRoots puts each copy right after its original, so that tasks are made after those they
// wait for.
func (e *execution) planRoots(all []*analysis.Analyzer) {
	e.rootRun, e.copies = all, views(all, e.o)
	if len(e.copies) == 0 {
		return
	}
	e.rootRun = nil
	for _, a := range all {
		e.rootRun = append(e.rootRun, a)
		e.local[a] = isLocal(e.o, a)
		if c := e.copies[a]; c != nil {
			e.rootRun = append(e.rootRun, c)
			e.copyOf[c], e.local[c] = a, true
		}
	}
}

// runOn returns the analyzers for a package of the roots.
func (e *execution) runOn(p *load.Package) []*analysis.Analyzer {
	if e.o.Select == nil || e.o.FactsOnly {
		return e.rootRun
	}
	sel := e.o.Select(p)
	run, ok := e.selected[sel]
	if !ok {
		keep := map[*analysis.Analyzer]bool{}
		for _, a := range e.exact.closure(append(slices.Clone(sel.Analyzers), e.withFacts...)) {
			keep[a] = true
		}
		for _, a := range e.rootRun {
			if keep[a] || keep[e.copyOf[a]] {
				run = append(run, a)
			}
		}
		e.selected[sel] = run
	}
	return run
}

func (e *execution) newNode(p *load.Package, mode check.Mode, run []*analysis.Analyzer) *node {
	n := &node{
		unit:      &check.Unit{Pkg: p, Mode: mode},
		root:      e.roots[p],
		listsPure: e.listsPure,
		run:       run,
		results:   map[*analysis.Analyzer]any{},
		failed:    map[*analysis.Analyzer]bool{},
		remaining: len(run),
		consumers: map[*analysis.Analyzer]int{},
		facts:     map[*analysis.Analyzer]*exports{},
		reruns:    e.copied.byCopy,
		exact:     e.exact,
		ofRules:   e.ofRules,
		twins:     e.exact.twinsAmong(run),
		differs:   map[*analysis.Analyzer]bool{},
		onDemand:  e.demand,
		deps:      &e.facts.deps,
	}
	n.readers.Store(1)
	if !n.root {
		plan := e.factsOf(p)
		n.deps, n.instead = &plan.deps, plan.instead
	}
	if n.root && len(e.copies) > 0 {
		n.views, n.copyOf, n.local = e.copies, e.copyOf, e.local
	}
	for _, a := range run {
		if len(a.FactTypes) > 0 {
			n.facts[a] = newExports()
		}
		for _, r := range a.Requires {
			n.consumers[n.requirement(a, r)]++
		}
		if orig := n.like(a); orig != nil {
			n.consumers[orig]++
		}
	}
	if e.plan != nil && len(run) > 0 {
		var sel *Selection
		if n.root && e.o.Select != nil {
			sel = e.o.Select(p)
		}
		n.works, n.plan = e.plan.of(n, sel), e.plan
	}
	return n
}

// mark plans a package and what it imports, which come before it in e.order.
func (e *execution) mark(p *load.Package) {
	if e.nodes[p] != nil || p.IsTestMain() {
		return
	}
	w := e.workOn(p)
	if w.reused != nil {
		e.mark(w.reused)
	}
	n := e.newNode(p, w.mode, w.run)
	if p.Standard && !e.roots[p] && e.o.StdTypes != nil && len(w.run) == 0 {
		n.export = e.o.StdTypes(p)
	}
	n.hasShipped, n.hasGiven = w.hasShipped, w.hasGiven
	if w.hasGiven || w.hasShipped {
		n.given, n.shipped = w.given, w.shipped
		for _, a := range e.withFacts {
			if len(a.FactTypes) > 0 && n.facts[a] == nil {
				n.facts[a] = newExports()
			}
		}
	}
	e.nodes[p] = n
	for _, dep := range p.Imports {
		e.mark(dep)
	}
	source := e.nodes[w.reused]
	if w.apart {
		source = newBodiesNode(n, e.bodyPlan, e.newNode)
		e.nodes[source.unit.Pkg] = source
		e.order = append(e.order, source.unit.Pkg)
	}
	if source != nil {
		n.takeFrom(source, e.bodyPlan, e.o.Fset, func() *bodySyntax {
			return newBodySyntax(source.unit.Pkg, slices.DeleteFunc(slices.Clone(source.unit.Files), func(f *ast.File) bool {
				return isTestFile(e.o.Fset.File(f.FileStart).Name())
			}))
		})
	}
	e.order = append(e.order, p)
}

// work is what a run does with a package.
type work struct {
	mode check.Mode
	run  []*analysis.Analyzer
	// given and shipped are the encoded facts that need no run, if there are any.
	given, shipped       []byte
	hasGiven, hasShipped bool
	// The facts from bodies come from those of the variant reused, or from a unit apart.
	reused *load.Package
	apart  bool
}

// workOn decides what to do with a package, by whether it is linted, where it is from and
// which facts there are already.
func (e *execution) workOn(p *load.Package) work {
	w := work{mode: check.ModeAPI}
	plan := e.factsOf(p)
	if e.roots[p] {
		w.mode, w.run = check.ModeFull, append(slices.Clip(e.runOn(p)), e.copied.run[p]...)
	} else if len(e.withFacts) > 0 {
		if e.o.Facts != nil {
			w.given, w.hasGiven = e.o.Facts(p)
		}
		if p.Standard && e.o.StdFacts != nil {
			w.shipped, w.hasShipped = e.o.StdFacts(p)
		}
		switch {
		case w.hasGiven:
		case !p.Standard:
			w.mode, w.run = plan.deps.mode, plan.deps.run
			if !inMainModule(p) || len(e.bodyPlan.facts) == 0 {
				break
			}
			if v := e.reuse.of(p); v != nil {
				w.reused = v
			} else if w.mode == check.ModeFull || p.Cgo {
				w.mode, w.run = check.ModeFull, e.withFacts
			} else {
				w.apart = true
			}
		case !w.hasShipped:
			w.mode, w.run = check.ModeFull, plan.withFacts
		case len(plan.stdRun) > 0:
			w.mode, w.run = plan.stdMode, plan.stdRun
		}
	}
	return w
}

// timed returns f, which counts its time with Options.Timer.
func (e *execution) timed(p *load.Package, phase string, f func()) func() {
	if e.o.Timer == nil || !e.o.Timer.From.IsZero() {
		return f
	}
	kind := "dep"
	if e.roots[p] {
		kind = "root"
	} else if p.Standard {
		kind = "std"
	}
	return func() {
		t := time.Now()
		f()
		d := time.Since(t)
		e.mu.Lock()
		e.res.Spent[[2]string{kind, phase}] += d
		e.mu.Unlock()
	}
}

// fail adds an error to the result.
func (e *execution) fail(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.res.Errors = append(e.res.Errors, err)
}

// SourceError is a source file that could not be read.
type SourceError struct{ Err error }

func (e *SourceError) Error() string { return e.Err.Error() }
func (e *SourceError) Unwrap() error { return e.Err }

// readSource reads a file to compile. One that cannot be read is an error of the run and
// not of the code: the package has no place to show it at, so it would only be missing.
func (e *execution) readSource(name string) ([]byte, error) {
	src, err := e.g.Sources.ReadFile(name)
	if err != nil {
		e.fail(&SourceError{err})
	}
	return src, err
}

// finish hands a package to Options.Finished once all of its analyzers have run.
func (e *execution) finish(n *node) {
	if e.o.Finished == nil || n.of != nil {
		return
	}
	// What the entry refers to is known once all facts are taken: one of
	// them can need the bodies checked apart after all.
	for _, a := range n.takes() {
		n.take(a)
	}
	f := Finished{Unit: n.unit, Diagnostics: n.diags, Skipped: n.skipped}
	f.Kept, f.Pruned = n.checkedAgainst()
	if n.unit.Types != nil && (e.o.Refers == nil || e.o.Refers(n.unit.Pkg)) {
		f.Refers, f.DotImports = n.references(e.nodes)
	}
	if n.source != nil {
		if f.Reused = n.source.root; !f.Reused {
			f.Bodies = n.source.unit.Types
		}
	}
	f.Asked = n.asksOfAll()
	var err error
	if len(n.run)+len(n.takes()) > 0 && n.unit.Types != nil {
		f.Facts, f.FactsDigest, f.ObjectFacts, err = encodeFacts(n)
		f.FactObjects = n.factObjects()
	}
	e.mu.Lock()
	if err != nil {
		e.res.Errors = append(e.res.Errors, err)
	}
	e.unshared = e.unshared || n.hasFactError()
	f.Clean = len(e.res.Errors) == 0 && !e.unshared
	e.mu.Unlock()
	f.Release = n.release
	if n.source != nil {
		n.bodies.drop()
		n.source.release()
	}
	e.o.Finished(f)
}

func (e *execution) parse(n *node) {
	p := n.unit.Pkg
	if n.of != nil {
		n.parseBodies(e.g, e.copts, false)
		return
	}
	if n.export != nil {
		var err error
		if n.exported, err = n.export(); err != nil {
			e.fail(fmt.Errorf("%s: standard library types: %w", p.ID, err))
		}
		return
	}
	if e.readStored(n) {
		return
	}
	copts := e.copts
	if !n.root {
		// A package whose test variant is a root has the same files,
		// and the two would race for them.
		copts.Preparse = nil
	}
	popts := copts
	if n.unit.Mode == check.ModeDecl && n.deps.markers != nil {
		srcs, read := readSources(p.Built().GoFiles, e.copts.ReadFile)
		if n.deps.factless(srcs) {
			n.unit.Mode, n.factless = check.ModeAPI, true
		}
		popts.ReadFile = read
	}
	check.Parse(popts, n.unit)
	if n.unit.Mode == check.ModeDecl && n.deps.needsBodies(n.unit) {
		// Parsed again: below ModeFull the bodies were blanked.
		n.unit.Mode = check.ModeFull
		n.unit.ParseErrors = nil
		check.Parse(copts, n.unit)
	}
	if n.prunable && n.unit.Mode != check.ModeFull && len(n.unit.ParseErrors) == 0 {
		n.kept, n.pruned = keptImports(n.unit), true
	}
	if n.views != nil {
		if kept := keptFiles(n.unit.Files, e.o.Skip); len(kept) < len(n.unit.Files) {
			n.files = kept
		}
	}
}

// typeCheckWith type-checks a package, or reads its types. find returns the nodes of what
// it imports.
func (e *execution) typeCheckWith(n *node, find func(*load.Package) *node) {
	u := n.unit
	for _, dep := range n.imports() {
		if dn := find(dep); dn != nil {
			u.Import(dn.unit)
		}
	}
	if n.export != nil {
		e.readExport(n, find)
	} else if n.exported == nil || !e.useStored(n, find) {
		e.checkSource(n, find)
	}
	if u.Types != nil {
		if err := n.decodeFacts(e.owners); err != nil {
			e.fail(err)
		}
		e.byTypes.Store(u.Types, n)
		if n.of != nil {
			n.open, n.syntax = n.syntax.mayNotBeNilAmong(u.Info), nil
		}
	}
}

// readExport takes the types of a package of the standard library from its export data.
func (e *execution) readExport(n *node, find func(*load.Package) *node) {
	p, u := n.unit.Pkg, n.unit
	// Export data of one package also declares what it uses of
	// the packages it imports, so all reads share one map and
	// one lock; dependencies are read first, as they finish
	// first.
	e.std.Lock()
	// Copies of a package with the same path (PGO's) share the
	// package read first: reading it again would set the imports
	// of a package others may be using.
	pkg := e.std.types[p.PkgPath]
	var err error
	if pkg == nil || !pkg.Complete() {
		pkg, err = gcexportdata.Read(bytes.NewReader(n.exported), e.o.Fset, e.std.types, p.PkgPath)
		if pkg != nil {
			// Export data lists as imports only the packages its
			// API refers to; analyzers that walk Imports (musttag)
			// expect what the source imports, as a checked package
			// has.
			pkg.SetImports(e.importsOf(p, find))
		}
	}
	e.std.Unlock()
	n.export, n.exported, n.fromExport = nil, nil, true
	if err != nil {
		e.fail(fmt.Errorf("%s: reading standard library types: %w", p.ID, err))
	}
	u.Types = pkg
}

// importsOf returns the types of what p imports, as far as the run has them.
func (e *execution) importsOf(p *load.Package, find func(*load.Package) *node) (imps []*types.Package) {
	for _, dep := range p.Imports {
		if dep.PkgPath == "unsafe" {
			imps = append(imps, types.Unsafe)
		} else if dn := find(dep); dn != nil && dn.unit.Types != nil {
			imps = append(imps, dn.unit.Types)
		}
	}
	return imps
}

func (e *execution) checkSource(n *node, find func(*load.Package) *node) {
	p, u := n.unit.Pkg, n.unit
	// go/types does not end on some invalid types, and only this says
	// which package it is on.
	checked := p
	if n.of != nil {
		checked = n.of.unit.Pkg
	}
	done := e.slow.watch(nil, checked)
	check.TypeCheck(e.copts, u, func(id string) *types.Package {
		dep := e.g.ByID[id]
		if n.pruned && dep != nil && !slices.Contains(n.kept, dep) {
			// Nothing the checked source declares refers to it.
			pkg := types.NewPackage(dep.PkgPath, dep.Name)
			pkg.MarkComplete()
			return pkg
		}
		if dn := find(dep); dn != nil {
			return dn.unit.Types
		}
		return nil
	})
	done()
	// Export data of its importers must refer to this package, not
	// declare it again: the two would have different types.
	if u.Types != nil && !n.again && (p.Standard && p.ForTest == "" || e.mayBeStored(n)) {
		e.std.Lock()
		if e.std.types[p.PkgPath] == nil {
			e.std.types[p.PkgPath] = u.Types
		}
		e.std.Unlock()
	}
}

func (e *execution) typeCheck(n *node) {
	e.typeCheckWith(n, func(p *load.Package) *node { return e.nodes[p] })
}

// checkedNode returns the node of a package that is not left out, or nil.
func (e *execution) checkedNode(p *load.Package) *node {
	if n := e.nodes[p]; n != nil && !n.skipped {
		return n
	}
	return nil
}

// orLate is checkedNode that also finds what lateTypes checked. The caller holds e.lateMu.
func (e *execution) orLate(p *load.Package) *node {
	return cmp.Or(e.checkedNode(p), e.late[p])
}

// lateTypes returns the types of a package, which it checks when the run left it out as one
// that only bodies refer to. The caller holds e.lateMu.
func (e *execution) lateTypes(d *load.Package) *types.Package {
	if n := e.orLate(d); n != nil {
		return n.unit.Types
	}
	n := e.newNode(d, check.ModeAPI, nil)
	e.late[d] = n
	if d.Standard && e.o.StdTypes != nil {
		n.export = e.o.StdTypes(d)
	}
	if d.Standard && e.o.StdFacts != nil {
		n.shipped, n.hasShipped = e.o.StdFacts(d)
	}
	if left := e.nodes[d]; left != nil && inMainModule(d) {
		n.given, n.hasGiven = left.given, left.hasGiven
	}
	for _, a := range e.withFacts {
		if (d.Standard || n.hasGiven) && len(a.FactTypes) > 0 {
			n.facts[a] = newExports()
		}
	}
	n.prunable = !d.Standard
	e.parse(n)
	for _, dd := range n.imports() {
		e.lateTypes(dd)
	}
	e.typeCheckWith(n, e.orLate)
	return n.unit.Types
}

// answer has e.demand ask this run.
func (e *execution) answer() {
	e.demand.owner = func(p *types.Package) *node {
		if v, ok := e.byTypes.Load(p); ok {
			return v.(*node)
		}
		return nil
	}
	e.demand.node = func(p *load.Package) *node {
		if n := e.checkedNode(p); n != nil {
			return n // without the lock
		}
		e.lateMu.Lock()
		defer e.lateMu.Unlock()
		return e.late[p]
	}
	e.demand.types = func(p *load.Package) *types.Package {
		if n := e.checkedNode(p); n != nil {
			return n.unit.Types
		}
		e.lateMu.Lock()
		defer e.lateMu.Unlock()
		return e.lateTypes(p)
	}
	e.demand.wholePackage = e.wholePackage
	e.demand.checkAgain = func(on *node) *node {
		on.againOnce.Do(func() {
			e.lateMu.Lock()
			defer e.lateMu.Unlock()
			n := e.newNode(on.unit.Pkg, check.ModeAPI, nil)
			n.prunable, n.again = true, true
			e.parse(n)
			for _, d := range n.imports() {
				e.lateTypes(d)
			}
			e.typeCheckWith(n, e.orLate)
			on.checked = n
		})
		return on.checked
	}
}

// wholePackage runs a on all bodies of a package, and returns the facts of its objects.
func (e *execution) wholePackage(a *analysis.Analyzer, on *node) map[place]analysis.Fact {
	if on.unit.Pkg.Cgo {
		return nil
	}
	m := newBodiesNode(on, e.bodyPlan, e.newNode)
	m.parseBodies(e.g, e.copts, true)
	if m.factless {
		return nil
	}
	e.lateMu.Lock()
	for _, d := range m.imports() {
		e.lateTypes(d)
	}
	e.typeCheckWith(m, e.orLate)
	e.lateMu.Unlock()
	for _, a := range Closure([]*analysis.Analyzer{a}) {
		_, _ = runAction(e.o, m, a, &e.byTypes, e.enabled, e.slow)
	}
	out := map[place]analysis.Fact{}
	for k, f := range m.facts[a].own.obj {
		if at, ok := placeOf(e.o.Fset, k.obj); ok {
			out[at] = f
		}
	}
	return out
}

// schedule makes the tasks of a package. Those of what it imports are there already.
func (e *execution) schedule(p *load.Package) {
	n := e.nodes[p]
	if n.of == nil {
		e.res.Units[p] = n.unit
	}
	h := e.height[p]
	n.parse = &task{priority: 3*h + 1, run: e.timed(p, "parse", func() {
		if !n.needed(e.importers[p], e.nodes) {
			n.skipped = true
			return
		}
		e.parse(n)
		if e.o.Parsed != nil {
			of := n
			if n.of != nil {
				of = n.of
			}
			e.o.Parsed(of.unit.Pkg)
		}
	})}
	n.check = &task{priority: 3*h + 2, run: e.timed(p, "check", func() {
		// A unit for bodies of which none is left has nothing to check.
		if !n.skipped && (n.of == nil || !n.factless) {
			e.typeCheck(n)
			e.mu.Lock()
			e.res.CheckDone = max(e.res.CheckDone, time.Since(e.start))
			e.mu.Unlock()
		}
		if len(n.run) == 0 && n.source == nil {
			e.finish(n)
		}
	})}
	n.check.after(n.parse)
	for _, dep := range p.Imports {
		if dn := e.nodes[dep]; dn != nil {
			n.check.after(dn.check)
		}
	}
	e.tasks = append(e.tasks, n.parse, n.check)
	e.scheduleActions(n, h)
	if n.source != nil {
		e.scheduleTaken(n, h)
	}
}

// scheduleActions makes the tasks of the analyzers.
func (e *execution) scheduleActions(n *node, h int) {
	p := n.unit.Pkg
	n.actions = map[*analysis.Analyzer]*task{}
	together := map[[2]int]*task{} // by group and rerun
	for _, a := range n.run {
		rerun := 0
		if rc := n.reruns[a]; rc != nil {
			rerun = rc.rerun
		}
		run := e.timed(p, "analyze", func() {
			diags, err := runAction(e.o, n, a, &e.byTypes, e.enabled, e.slow)
			e.mu.Lock()
			e.res.Diagnostics = append(e.res.Diagnostics, diags...)
			if err != nil {
				e.res.Errors = append(e.res.Errors, err)
			}
			e.mu.Unlock()
			if n.done(diags) && n.source == nil {
				e.finish(n)
			}
		})
		group := e.alone[n.original(a)]
		t := together[[2]int{group, rerun}]
		if t == nil {
			t = &task{priority: 3 * h, run: run, group: group}
			if group != 0 {
				// These run one after another, so they start as soon as they can.
				t.priority += 3 * len(e.order)
				together[[2]int{group, rerun}] = t
			}
			t.after(n.check)
			e.tasks = append(e.tasks, t)
			if len(e.o.Reruns) > 0 {
				e.actionTasks[rerun] = append(e.actionTasks[rerun], t)
			}
		} else {
			t.also(run)
		}
		for _, r := range a.Requires {
			if before := n.actions[n.requirement(a, r)]; before != t {
				t.after(before)
			}
		}
		if orig := n.like(a); orig != nil && n.actions[orig] != t {
			t.after(n.actions[orig])
		}
		if len(a.FactTypes) > 0 {
			t.after(e.behind.prereqs(p, a)...)
		}
		n.actions[a] = t
	}
}

// scheduleTaken makes the task that ends a package with facts from the bodies of another
// unit.
func (e *execution) scheduleTaken(n *node, h int) {
	n.bodies.alone = func(printf bool) *node {
		m := newBodiesNode(n, e.bodyPlan, e.newNode)
		m.parseBodies(e.g, e.copts, printf)
		if !m.factless {
			e.typeCheck(m)
		}
		return m
	}
	n.bodies.act = func(m *node, a *analysis.Analyzer) {
		if _, err := runAction(e.o, m, a, &e.byTypes, e.enabled, e.slow); err != nil {
			e.fail(err)
		}
	}
	if e.o.Finished != nil {
		t := &task{priority: 3 * h, run: func() { e.finish(n) }}
		t.after(n.check, n.source.check)
		for _, own := range n.actions {
			t.after(own)
		}
		for _, a := range n.takes() {
			t.after(e.behind.source(n, a)...)
		}
		e.tasks = append(e.tasks, t)
	}
}

// exportFacts encodes the facts of every package.
func (e *execution) exportFacts() {
	e.res.Facts = map[*load.Package][]byte{}
	// In dependency order: gob numbers types in the order it first
	// meets them, so map order would change the bytes between runs.
	for _, p := range e.order {
		n := e.nodes[p]
		if len(n.run)+len(n.takes()) == 0 || n.unit.Types == nil || n.of != nil {
			continue
		}
		data, _, _, err := encodeFacts(n)
		if err != nil {
			e.res.Errors = append(e.res.Errors, err)
			continue
		}
		e.res.Facts[p] = data
	}
}
