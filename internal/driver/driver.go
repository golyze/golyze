// Package driver parses, type-checks and analyzes a package graph.
//
// Work is a graph of tasks: parse a package, type-check it after its
// imports, and run each analyzer on it after the analyzers it requires
// and, when the analyzer uses facts, after the same analyzer on the
// packages it imports. Scheduling single analyzers rather than whole
// packages lets expensive analyzers without facts (building IR above all)
// run in parallel across the graph, leaving only fact propagation on the
// dependency chain.
//
// Every package comes from one type-checking universe, so a types.Object
// is the same pointer in the package that declares it and in its
// importers, and facts are kept as plain values keyed by object. Those of an
// analyzer golyze does not know are encoded and decoded once on the way to
// importers, which then read the same whether the package is analyzed in
// this run or comes from the cache.
package driver

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"reflect"
	"runtime"
	"runtime/pprof"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/types/objectpath"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// Diagnostic is one analyzer report on a root package.
type Diagnostic struct {
	Analyzer *analysis.Analyzer
	// Rerun is 0 for the first run of the analyzer on the package, and i+1
	// for Options.Reruns[i].
	Rerun int
	analysis.Diagnostic
}

// Options control one run.
type Options struct {
	Fset *token.FileSet
	// Preparse holds root files parsed into Fset before the listing.
	Preparse *check.Preparse
	// Refers, when set, says which packages record what they refer to in
	// their dependencies (check.Unit.Refers).
	Refers func(*load.Package) bool
	// ReadFile is what analyzers read files with; nil reads from disk.
	ReadFile  func(string) ([]byte, error)
	Sizes     types.Sizes
	Procs     int
	Analyzers []*analysis.Analyzer // whose diagnostics are reported
	// Select, when set, says which of Analyzers run on a root. Those with
	// facts run on every root, for its importers.
	Select func(root *load.Package) *Selection
	// Timer, when set, adds up what the analyzers cost, and has the run fill
	// Result.Spent.
	Timer *Timer
	// Slow, when set, is called once for a run of an analyzer on a package,
	// or for the type check of a package (the analyzer is nil then), that has
	// not returned after SlowAfter, while it goes on. Calls come one at a
	// time, and none is made after Run returns.
	Slow      func(*analysis.Analyzer, *load.Package)
	SlowAfter time.Duration
	// Labels runs each analyzer under a pprof label with its name.
	Labels bool
	// Facts returns facts computed earlier for a dependency, as
	// Result.Facts holds them. A package with facts is checked without
	// function bodies and runs no analyzers.
	Facts func(p *load.Package) ([]byte, bool)
	// StdFacts returns the facts golyze ships about a standard library
	// package, those of the analyzers that Shipped holds for. Only the others
	// run on such a package, and only theirs are in Facts and Finished.
	StdFacts func(p *load.Package) ([]byte, bool)
	// Shipped reports whether StdFacts has the facts of an analyzer. Nil means
	// KnownFacts, which also holds for a published analyzer that golyze knows
	// by its fact type but does not build in.
	Shipped func(a *analysis.Analyzer) bool
	// Answers returns what KeepAnswers was given for a package of another module, which has
	// to be as it was then, as have those that it imports.
	Answers     func(p *load.Package) []byte
	KeepAnswers func(p *load.Package, answers []byte)
	// FactsOnly runs only analyzers with facts, and what they require, on
	// the roots too.
	FactsOnly bool
	// ExportFacts fills Result.Facts.
	ExportFacts bool
	// Parsed, when set, is called after the files of a package were read, and
	// before a package that imports it is checked.
	Parsed func(*load.Package)
	// Finished, when set, is called once per package of the run as soon
	// as its check and analyzers are done, from the goroutine that
	// finished the last of them, so the caller can store a package while
	// others are still analyzed. Its facts are encoded for it there.
	Finished func(Finished)
	// Roots are the packages whose diagnostics are reported. A run that
	// only computes facts passes none: an empty list is not the graph's
	// roots.
	Roots []*load.Package
	// Compute lists more packages to run the facts analyzers on, as on a
	// dependency without given facts, though no root imports them.
	Compute []*load.Package
	// Maybe lists packages computed as those of Compute are, unless Prune
	// finds that no other package of the run refers to them.
	Maybe []*load.Package
	// Prune checks a dependency against only the imports its checked
	// source refers to, and leaves out packages only such imports reach.
	Prune bool
	// StdTypes returns the export data of a standard library package, or
	// nil. A package with export data, and no facts to compute, is read
	// from it instead of being parsed and checked.
	StdTypes func(p *load.Package) []byte
	// Skip reports whether the diagnostics in a root's file are dropped
	// whatever they are. Local analyzers do not see such a file, unless it
	// holds a line directive.
	Skip func(*ast.File) bool
	// Local marks analyzers whose diagnostics in a file depend only on that
	// file's syntax and the whole package's types and facts, so that run on
	// fewer files they report the same in those files. One with facts or a
	// result is not taken as local.
	Local map[*analysis.Analyzer]bool
	// Views marks analyzers whose result is made from the pass's files
	// alone, such as inspect: a local analyzer takes the result of a copy
	// run on the files it sees.
	Views map[*analysis.Analyzer]bool
	// Reruns run some of Analyzers again on roots, in this order, each with
	// other settings of the same analyzers.
	Reruns []Rerun
	// RerunRequired marks the analyzers that run again before an analyzer
	// of a rerun that requires them, because the settings change their
	// results too. An analyzer with facts never is: importers and reruns
	// read the facts of the first run.
	RerunRequired map[*analysis.Analyzer]bool
	// Alone lists analyzers that do not run on two packages at once, by a number for
	// each group that does not either. They keep state in variables, which a group
	// shares. A process of go vet has one package only.
	Alone map[*analysis.Analyzer]int
}

// Selection is a set of analyzers that roots can share.
type Selection struct{ Analyzers []*analysis.Analyzer }

// Finished is one package whose check and analyzers are done.
type Finished struct {
	Unit *check.Unit
	// Diagnostics are the package's, when it is a root.
	Diagnostics []Diagnostic
	// Facts are what Result.Facts would hold for the package, and FactsDigest
	// identifies their content across processes.
	Facts       []byte
	FactsDigest [32]byte
	// FactObjects are the objects of the package that Facts has facts of Go
	// rules about.
	FactObjects []types.Object
	// Clean is false once the run has recorded an error, here or in any
	// package before.
	Clean bool
	// Pruned: the package was checked against Kept only, not against all
	// its imports.
	Pruned bool
	Kept   []*load.Package
	// Skipped: a package of Options.Maybe that no other package of the run
	// refers to; it was not computed.
	Skipped bool
	// Refers and DotImports are those of Unit, with those of the bodies that the
	// facts come from when they were checked apart. An object is nil when it is
	// not known in the packages that this one depends on.
	Refers     []types.Object
	DotImports []string
	// Asked are packages of other modules that may have edits, whose bodies were read
	// for facts about functions of theirs (see onDemand). The package depends on those
	// and on the bodies of what they import.
	Asked []*load.Package
	// Reused: the bodies are those of a root with the package's tests, which can
	// refer to packages that this one does not depend on.
	Reused bool
	// Bodies is the package as its bodies were checked, apart from Unit.
	Bodies *types.Package
	// Release, called once when the caller reads neither Unit.Files nor Unit.Info
	// any more, lets the run drop them. They are most of the memory of a root.
	// Of another package, they are gone before.
	Release func()
}

// Result of a run.
type Result struct {
	Units       map[*load.Package]*check.Unit
	Diagnostics []Diagnostic
	Errors      []error
	// Failed are the enabled analyzers that could not run on a root that
	// type-checks, since they or what they require returned an error.
	Failed []*analysis.Analyzer
	// CheckDone is when the last type check finished.
	CheckDone time.Duration
	// Facts holds, per package that ran analyzers with facts, the facts
	// they exported, when Options.ExportFacts.
	Facts map[*load.Package][]byte
	// Spent sums task time by kind of package ("root", "std", "dep") and
	// phase ("parse", "check", "analyze"), when Options.Timer is set.
	Spent map[[2]string]time.Duration
}

// NeedsFacts reports whether running analyzers requires running some
// analyzer on dependencies too.
func NeedsFacts(analyzers []*analysis.Analyzer) bool {
	return len(factsAmong(Closure(analyzers))) > 0
}

// FactAnalyzers lists the analyzers that running analyzers also runs on
// dependencies: those with facts and what they require.
func FactAnalyzers(analyzers []*analysis.Analyzer) []*analysis.Analyzer {
	return Closure(factsAmong(Closure(analyzers)))
}

// Closure lists analyzers with everything they require, requirements first.
func Closure(analyzers []*analysis.Analyzer) []*analysis.Analyzer {
	return closureOf(analyzers, func(_, r *analysis.Analyzer) *analysis.Analyzer { return r })
}

// closureOf is Closure where a takes requirement(a, r) for r.
func closureOf(analyzers []*analysis.Analyzer, requirement func(a, r *analysis.Analyzer) *analysis.Analyzer) []*analysis.Analyzer {
	var out []*analysis.Analyzer
	seen := map[*analysis.Analyzer]bool{}
	var visit func(a *analysis.Analyzer)
	visit = func(a *analysis.Analyzer) {
		if seen[a] {
			return
		}
		seen[a] = true
		for _, r := range a.Requires {
			visit(requirement(a, r))
		}
		out = append(out, a)
	}
	for _, a := range analyzers {
		visit(a)
	}
	return out
}

// factsAmong lists the analyzers of all with facts.
func factsAmong(all []*analysis.Analyzer) []*analysis.Analyzer {
	var withFacts []*analysis.Analyzer
	for _, a := range all {
		if len(a.FactTypes) > 0 {
			withFacts = append(withFacts, a)
		}
	}
	return withFacts
}

type node struct {
	export     []byte // see Options.StdTypes
	fromExport bool
	unit       *check.Unit
	root       bool
	run        []*analysis.Analyzer
	// bodyOnly is depPlan.bodyOnly for a dependency planned at ModeDecl.
	bodyOnly map[*analysis.Analyzer]bool
	// factless: a dependency planned at ModeDecl was found to hold none of
	// depPlan.markers, so it is checked at ModeAPI and its analyzers skipped.
	factless bool

	// source, on a dependency in the main module, has the facts that come from
	// its function bodies: a root that is the same package, or a unit for the
	// bodies alone, whose of is this node. See bodyfacts.go.
	source, of *node
	bodies     *bodyFacts
	// syntax and open are of a unit for bodies: its declarations, until it is
	// checked, and then the functions whose nilness facts something reads.
	syntax *bodySyntax
	open   map[types.Object]bool

	parse, check *task
	actions      map[*analysis.Analyzer]*task

	// prunable: the package may be checked against only the imports its
	// checked source refers to, found once it is parsed. pruned: it is,
	// and kept lists them; the others are given as empty packages.
	prunable bool
	pruned   bool
	kept     []*load.Package
	// static: the package is needed whatever the parsed sources show;
	// otherwise its parse waits for its importers', and it is skipped
	// unless one of them that is needed refers to it.
	static  bool
	skipped bool

	given   []byte // facts from Options.Facts
	shipped []byte // facts from Options.StdFacts
	// hasShipped: Options.StdFacts has the package.
	hasShipped bool

	// On roots, when Options.Skip is set: views holds the copy of each
	// view, copyOf the reverse, and local the analyzers that take views'
	// copies (the local ones and the copies). files are the files they
	// see, when Skip matched some; nil means all of them.
	views, copyOf map[*analysis.Analyzer]*analysis.Analyzer
	local         map[*analysis.Analyzer]bool
	files         []*ast.File

	// readers counts who may still read the syntax and the type information of a
	// root once its analyzers are done: the caller, and the nodes whose source it is.
	readers atomic.Int32

	mu        sync.Mutex
	results   map[*analysis.Analyzer]any
	failed    map[*analysis.Analyzer]bool
	remaining int // analyzer tasks not yet finished; at 0 syntax is dropped
	diags     []Diagnostic
	consumers map[*analysis.Analyzer]int

	// facts exported by this package's passes, one entry per fact analyzer,
	// allocated up front so passes on the same package never write the map
	// concurrently.
	facts map[*analysis.Analyzer]*exports

	reruns map[*analysis.Analyzer]*rerunCopy
	exact  *exactCopies
	// twins has the original of each copy of exact, where both run. differs
	// are the copies that read another fact than the original, or took the
	// result of one that did.
	twins   map[*analysis.Analyzer]*analysis.Analyzer
	differs map[*analysis.Analyzer]bool
	// asked has what onDemand found out about functions of this package, and asks the
	// packages that the analyzers of this one asked it about.
	onDemand *onDemand
	askOnce  sync.Once
	asked    *asked
	asks     map[*load.Package]bool
	// works says what each run is counted as, with Options.Timer.
	works map[*analysis.Analyzer]*Work
	plan  *workPlan
}

type objKey struct {
	obj types.Object
	t   reflect.Type
}

// Run parses, type-checks and analyzes the packages the roots of g need.
func Run(g *load.Graph, o Options) *Result {
	procs := o.Procs
	if procs <= 0 {
		procs = runtime.GOMAXPROCS(0)
	}
	exact := newExactCopies(nil)
	if !o.FactsOnly { // which runs every analyzer with facts on every package
		exact = newExactCopies(o.Analyzers)
	}
	all := exact.closure(o.Analyzers)
	withFacts := exact.closure(factsAmong(all))
	if o.FactsOnly {
		all = withFacts
	}
	unknown := exact.unknown(withFacts, o.Shipped)
	alone := aloneGroups(o.Alone, exact, all)
	registerFacts(withFacts)
	owners := map[factOwner]*analysis.Analyzer{}
	for _, a := range withFacts {
		for _, f := range a.FactTypes {
			owners[factOwner{a.Name, reflect.TypeOf(f)}] = a
		}
	}
	enabled := map[*analysis.Analyzer]bool{}
	for _, a := range o.Analyzers {
		enabled[a] = true
	}
	rootList := o.Roots
	roots := map[*load.Package]bool{}
	for _, r := range rootList {
		roots[r] = true
	}
	if o.ReadFile == nil {
		o.ReadFile = os.ReadFile
	}
	copts := check.Options{Fset: o.Fset, Sizes: o.Sizes, Preparse: o.Preparse, Refers: o.Refers, ReadFile: g.Sources.ReadFile}
	var stdMu sync.Mutex
	stdImports := map[string]*types.Package{}
	deps := planDeps(exact, withFacts)
	// A standard library package with shipped facts runs only the analyzers
	// whose facts are not shipped. When all of those take their facts from
	// declarations, its function bodies are not checked for them either.
	stdMode, stdRun := check.ModeFull, unknown
	if declOnly(exact, unknown) {
		if p := planDeps(exact, unknown); p.mode == check.ModeDecl {
			stdMode, stdRun = p.mode, p.run
		}
	}
	bodyPlan := planBodies(exact, withFacts)
	copies := views(all, o)
	copyOf := map[*analysis.Analyzer]*analysis.Analyzer{}
	local := map[*analysis.Analyzer]bool{}
	rootRun := all
	if len(copies) > 0 {
		// Each copy right after its original, so that tasks are made
		// after those they wait for.
		rootRun = nil
		for _, a := range all {
			rootRun = append(rootRun, a)
			local[a] = isLocal(o, a)
			if c := copies[a]; c != nil {
				rootRun = append(rootRun, c)
				copyOf[c], local[c] = a, true
			}
		}
	}
	selected := map[*Selection][]*analysis.Analyzer{}
	runOn := func(p *load.Package) []*analysis.Analyzer {
		if o.Select == nil || o.FactsOnly {
			return rootRun
		}
		sel := o.Select(p)
		run, ok := selected[sel]
		if !ok {
			keep := map[*analysis.Analyzer]bool{}
			for _, a := range exact.closure(append(slices.Clone(sel.Analyzers), withFacts...)) {
				keep[a] = true
			}
			for _, a := range rootRun {
				if keep[a] || keep[copyOf[a]] {
					run = append(run, a)
				}
			}
			selected[sel] = run
		}
		return run
	}
	var plan *workPlan
	if o.Timer != nil {
		plan = newWorkPlan(o.Timer, exact, o.Analyzers)
	}
	copied := newRerunCopies(o)
	for c, rc := range copied.byCopy {
		enabled[c] = enabled[rc.orig]
	}
	demand := &onDemand{o: o, copts: copts, exact: exact}
	// Every package a root imports is needed for its types; with facts,
	// the fact analyzers also run on all of them.
	nodes := map[*load.Package]*node{}
	reuse := newReusable(rootList, append(slices.Clone(o.Compute), o.Maybe...), g.Sources)
	newNode := func(p *load.Package, mode check.Mode, run []*analysis.Analyzer) *node {
		n := &node{
			unit:      &check.Unit{Pkg: p, Mode: mode},
			root:      roots[p],
			run:       run,
			results:   map[*analysis.Analyzer]any{},
			failed:    map[*analysis.Analyzer]bool{},
			remaining: len(run),
			consumers: map[*analysis.Analyzer]int{},
			facts:     map[*analysis.Analyzer]*exports{},
			reruns:    copied.byCopy,
			exact:     exact,
			twins:     exact.twinsAmong(run),
			differs:   map[*analysis.Analyzer]bool{},
			onDemand:  demand,
		}
		n.readers.Store(1)
		if mode == check.ModeDecl {
			n.bodyOnly = deps.bodyOnly
		}
		if n.root && len(copies) > 0 {
			n.views, n.copyOf, n.local = copies, copyOf, local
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
		if plan != nil && len(run) > 0 {
			var sel *Selection
			if n.root && o.Select != nil {
				sel = o.Select(p)
			}
			n.works, n.plan = plan.of(n, sel), plan
		}
		return n
	}
	var order []*load.Package
	var mark func(p *load.Package)
	mark = func(p *load.Package) {
		if nodes[p] != nil || p.IsTestMain() {
			return
		}
		mode := check.ModeAPI
		run := []*analysis.Analyzer(nil)
		var given, shipped []byte
		var hasGiven, hasShipped bool
		var source *node
		apart := false
		if roots[p] {
			mode, run = check.ModeFull, append(slices.Clip(runOn(p)), copied.run[p]...)
		} else if len(withFacts) > 0 {
			if o.Facts != nil {
				given, hasGiven = o.Facts(p)
			}
			if p.Standard && o.StdFacts != nil {
				shipped, hasShipped = o.StdFacts(p)
			}
			switch {
			case hasGiven:
			case !p.Standard:
				mode, run = deps.mode, deps.run
				if !inMainModule(p) || len(bodyPlan.facts) == 0 {
					break
				}
				if v := reuse.of(p); v != nil {
					mark(v)
					source = nodes[v]
				} else if mode == check.ModeFull || p.Cgo {
					mode, run = check.ModeFull, withFacts
				} else {
					apart = true
				}
			case !hasShipped:
				mode, run = check.ModeFull, withFacts
			case len(unknown) > 0:
				mode, run = stdMode, stdRun
			}
		}
		n := newNode(p, mode, run)
		if p.Standard && !roots[p] && o.StdTypes != nil && len(run) == 0 {
			n.export = o.StdTypes(p)
		}
		n.hasShipped = hasShipped
		if hasGiven || hasShipped {
			n.given, n.shipped = given, shipped
			for _, a := range withFacts {
				if len(a.FactTypes) > 0 && n.facts[a] == nil {
					n.facts[a] = newExports()
				}
			}
		}
		nodes[p] = n
		for _, dep := range p.Imports {
			mark(dep)
		}
		if apart {
			source = newBodiesNode(n, bodyPlan, newNode)
			nodes[source.unit.Pkg] = source
			order = append(order, source.unit.Pkg)
		}
		if source != nil {
			n.takeFrom(source, bodyPlan, o.Fset, func() *bodySyntax {
				return newBodySyntax(source.unit.Pkg, slices.DeleteFunc(slices.Clone(source.unit.Files), func(f *ast.File) bool {
					return isTestFile(o.Fset.File(f.FileStart).Name())
				}))
			})
		}
		order = append(order, p)
	}
	for _, r := range rootList {
		mark(r)
	}
	for _, p := range o.Compute {
		mark(p)
	}
	for _, p := range o.Maybe {
		mark(p)
	}
	sources := append(slices.Clone(rootList), o.Compute...)
	importers := planPrune(order, nodes, sources, o.Prune)

	var byTypes sync.Map // *types.Package -> *node, filled as packages are checked
	height := heights(order, nodes, g.Sources)
	var resMu sync.Mutex
	// unshared: some facts could not be encoded, reported once the run is over.
	unshared := false
	res := &Result{Units: map[*load.Package]*check.Unit{}, Spent: map[[2]string]time.Duration{}}
	timed := func(p *load.Package, phase string, f func()) func() {
		if o.Timer == nil || !o.Timer.From.IsZero() {
			return f
		}
		kind := "dep"
		if roots[p] {
			kind = "root"
		} else if p.Standard {
			kind = "std"
		}
		return func() {
			t := time.Now()
			f()
			d := time.Since(t)
			resMu.Lock()
			res.Spent[[2]string{kind, phase}] += d
			resMu.Unlock()
		}
	}
	finish := func(n *node) {
		if o.Finished == nil || n.of != nil {
			return
		}
		// What the entry refers to is known once all facts are taken: one of
		// them can need the bodies checked apart after all.
		for _, a := range n.takes() {
			n.take(a)
		}
		f := Finished{Unit: n.unit, Diagnostics: n.diags, Skipped: n.skipped}
		f.Kept, f.Pruned = n.checkedAgainst()
		if n.unit.Types != nil && (o.Refers == nil || o.Refers(n.unit.Pkg)) {
			f.Refers, f.DotImports = n.references(nodes)
		}
		if n.source != nil {
			if f.Reused = n.source.root; !f.Reused {
				f.Bodies = n.source.unit.Types
			}
		}
		f.Asked = n.asksOfAll()
		var err error
		if len(n.run)+len(n.takes()) > 0 && n.unit.Types != nil {
			f.Facts, f.FactsDigest, err = encodeFacts(n)
			f.FactObjects = n.factObjects()
		}
		resMu.Lock()
		if err != nil {
			res.Errors = append(res.Errors, err)
		}
		unshared = unshared || n.hasFactError()
		f.Clean = len(res.Errors) == 0 && !unshared
		resMu.Unlock()
		f.Release = n.release
		if n.source != nil {
			n.bodies.drop()
			n.source.release()
		}
		o.Finished(f)
	}
	if o.Finished != nil {
		fixFactTypeIDs(withFacts)
	}
	var tasks []*task
	// actionTasks holds the analyzer tasks of the first run, then those of
	// each rerun.
	actionTasks := make([][]*task, len(o.Reruns)+1)
	behind := newFactRuns(nodes)
	slow := &slowRuns{after: o.SlowAfter, report: o.Slow}
	t0 := time.Now()
	parse := func(n *node) {
		p := n.unit.Pkg
		if n.of != nil {
			n.parseBodies(g, copts, false)
			return
		}
		if n.export != nil {
			return
		}
		copts := copts
		if !n.root {
			// A package whose test variant is a root has the same files,
			// and the two would race for them.
			copts.Preparse = nil
		}
		popts := copts
		if n.unit.Mode == check.ModeDecl && deps.markers != nil {
			srcs, read := readSources(p.Built().GoFiles, g.Sources.ReadFile)
			if deps.factless(srcs) {
				n.unit.Mode, n.factless = check.ModeAPI, true
			}
			popts.ReadFile = read
		}
		check.Parse(popts, n.unit)
		if n.unit.Mode == check.ModeDecl && deps.needsBodies(n.unit) {
			// Parsed again: below ModeFull the bodies were blanked.
			n.unit.Mode = check.ModeFull
			n.unit.ParseErrors = nil
			check.Parse(copts, n.unit)
		}
		if n.prunable && n.unit.Mode != check.ModeFull && len(n.unit.ParseErrors) == 0 {
			n.kept, n.pruned = keptImports(n.unit), true
		}
		if n.views != nil {
			if kept := keptFiles(n.unit.Files, o.Skip); len(kept) < len(n.unit.Files) {
				n.files = kept
			}
		}
	}
	typeCheckWith := func(n *node, find func(*load.Package) *node) {
		p, u := n.unit.Pkg, n.unit
		for _, dep := range n.imports() {
			if dn := find(dep); dn != nil {
				u.Import(dn.unit)
			}
		}
		if n.export != nil {
			// Export data of one package also declares what it uses of
			// the packages it imports, so all reads share one map and
			// one lock; dependencies are read first, as they finish
			// first.
			stdMu.Lock()
			// Copies of a package with the same path (PGO's) share the
			// package read first: reading it again would set the imports
			// of a package others may be using.
			pkg := stdImports[p.PkgPath]
			var err error
			if pkg == nil || !pkg.Complete() {
				pkg, err = gcexportdata.Read(bytes.NewReader(n.export), o.Fset, stdImports, p.PkgPath)
				if pkg != nil {
					// Export data lists as imports only the packages its
					// API refers to; analyzers that walk Imports (musttag)
					// expect what the source imports, as a checked package
					// has.
					var imps []*types.Package
					for _, dep := range p.Imports {
						if dep.PkgPath == "unsafe" {
							imps = append(imps, types.Unsafe)
						} else if dn := find(dep); dn != nil && dn.unit.Types != nil {
							imps = append(imps, dn.unit.Types)
						}
					}
					pkg.SetImports(imps)
				}
			}
			stdMu.Unlock()
			n.export, n.fromExport = nil, true
			if err != nil {
				resMu.Lock()
				res.Errors = append(res.Errors, fmt.Errorf("%s: reading standard library types: %w", p.ID, err))
				resMu.Unlock()
			}
			u.Types = pkg
		} else {
			// go/types does not end on some invalid types, and only this says
			// which package it is on.
			checked := p
			if n.of != nil {
				checked = n.of.unit.Pkg
			}
			done := slow.watch(nil, checked)
			check.TypeCheck(copts, u, func(id string) *types.Package {
				dep := g.ByID[id]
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
			if p.Standard && p.ForTest == "" && u.Types != nil {
				stdMu.Lock()
				if stdImports[p.PkgPath] == nil {
					stdImports[p.PkgPath] = u.Types
				}
				stdMu.Unlock()
			}
		}
		if u.Types != nil {
			if err := n.decodeFacts(owners); err != nil {
				resMu.Lock()
				res.Errors = append(res.Errors, err)
				resMu.Unlock()
			}
			byTypes.Store(u.Types, n)
			if n.of != nil {
				n.open, n.syntax = n.syntax.mayNotBeNilAmong(u.Info), nil
			}
		}
	}
	typeCheck := func(n *node) { typeCheckWith(n, func(p *load.Package) *node { return nodes[p] }) }
	demand.owner = func(p *types.Package) *node {
		if v, ok := byTypes.Load(p); ok {
			return v.(*node)
		}
		return nil
	}
	// late has the packages that only bodies refer to, which were left out.
	late := map[*load.Package]*node{}
	var lateMu sync.Mutex
	var checked func(d *load.Package) *types.Package
	checked = func(d *load.Package) *types.Package {
		if n := nodes[d]; n != nil && !n.skipped {
			return n.unit.Types
		}
		if n := late[d]; n != nil {
			return n.unit.Types
		}
		n := newNode(d, check.ModeAPI, nil)
		late[d] = n
		if d.Standard && o.StdTypes != nil {
			n.export = o.StdTypes(d)
		}
		if d.Standard && o.StdFacts != nil {
			n.shipped, n.hasShipped = o.StdFacts(d)
		}
		for _, a := range withFacts {
			if d.Standard && len(a.FactTypes) > 0 {
				n.facts[a] = newExports()
			}
		}
		n.prunable = !d.Standard
		parse(n)
		for _, dd := range n.imports() {
			checked(dd)
		}
		typeCheckWith(n, func(d *load.Package) *node {
			if n := nodes[d]; n != nil && !n.skipped {
				return n
			}
			return late[d]
		})
		return n.unit.Types
	}
	demand.node = func(d *load.Package) *node {
		if n := nodes[d]; n != nil && !n.skipped {
			return n
		}
		lateMu.Lock()
		defer lateMu.Unlock()
		return late[d]
	}
	demand.types = func(d *load.Package) *types.Package {
		if n := nodes[d]; n != nil && !n.skipped {
			return n.unit.Types
		}
		lateMu.Lock()
		defer lateMu.Unlock()
		return checked(d)
	}
	demand.wholePackage = func(a *analysis.Analyzer, on *node) map[objKey]analysis.Fact {
		if on.unit.Pkg.Cgo {
			return nil
		}
		m := newBodiesNode(on, bodyPlan, newNode)
		m.parseBodies(g, copts, true)
		if m.factless {
			return nil
		}
		lateMu.Lock()
		for _, d := range m.imports() {
			checked(d)
		}
		typeCheckWith(m, func(d *load.Package) *node {
			if n := nodes[d]; n != nil && !n.skipped {
				return n
			}
			return late[d]
		})
		lateMu.Unlock()
		for _, a := range Closure([]*analysis.Analyzer{a}) {
			_, _ = runAction(o, m, a, &byTypes, enabled, slow)
		}
		var enc objectpath.Encoder
		out := map[objKey]analysis.Fact{}
		for k, f := range m.facts[a].own.obj {
			if path, err := enc.For(k.obj); err == nil {
				if obj, err := objectpath.Object(on.unit.Types, path); err == nil {
					out[objKey{obj, k.t}] = f
				}
			}
		}
		return out
	}
	for _, p := range order {
		n := nodes[p]
		if n.of == nil {
			res.Units[p] = n.unit
		}
		h := height[p]
		n.parse = &task{priority: 3*h + 1, run: timed(p, "parse", func() {
			if !n.needed(importers[p], nodes) {
				n.skipped = true
				return
			}
			parse(n)
			if o.Parsed != nil {
				of := n
				if n.of != nil {
					of = n.of
				}
				o.Parsed(of.unit.Pkg)
			}
		})}
		n.check = &task{priority: 3*h + 2, run: timed(p, "check", func() {
			// A unit for bodies of which none is left has nothing to check.
			if !n.skipped && (n.of == nil || !n.factless) {
				typeCheck(n)
				resMu.Lock()
				res.CheckDone = max(res.CheckDone, time.Since(t0))
				resMu.Unlock()
			}
			if len(n.run) == 0 && n.source == nil {
				finish(n)
			}
		})}
		n.check.after(n.parse)
		for _, dep := range p.Imports {
			if dn := nodes[dep]; dn != nil {
				n.check.after(dn.check)
			}
		}
		tasks = append(tasks, n.parse, n.check)
		n.actions = map[*analysis.Analyzer]*task{}
		together := map[[2]int]*task{} // by group and rerun
		for _, a := range n.run {
			rerun := 0
			if rc := n.reruns[a]; rc != nil {
				rerun = rc.rerun
			}
			run := timed(p, "analyze", func() {
				diags, err := runAction(o, n, a, &byTypes, enabled, slow)
				resMu.Lock()
				res.Diagnostics = append(res.Diagnostics, diags...)
				if err != nil {
					res.Errors = append(res.Errors, err)
				}
				resMu.Unlock()
				if n.done(diags) && n.source == nil {
					finish(n)
				}
			})
			group := alone[n.original(a)]
			t := together[[2]int{group, rerun}]
			if t == nil {
				t = &task{priority: 3 * h, run: run, group: group}
				if group != 0 {
					// These run one after another, so they start as soon as they can.
					t.priority += 3 * len(order)
					together[[2]int{group, rerun}] = t
				}
				t.after(n.check)
				tasks = append(tasks, t)
				if len(o.Reruns) > 0 {
					actionTasks[rerun] = append(actionTasks[rerun], t)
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
				t.after(behind.prereqs(p, a)...)
			}
			n.actions[a] = t
		}
		if n.source != nil {
			n.bodies.alone = func(printf bool) *node {
				m := newBodiesNode(n, bodyPlan, newNode)
				m.parseBodies(g, copts, printf)
				if !m.factless {
					typeCheck(m)
				}
				return m
			}
			n.bodies.act = func(m *node, a *analysis.Analyzer) { _, _ = runAction(o, m, a, &byTypes, enabled, slow) }
			if o.Finished != nil {
				t := &task{priority: 3 * h, run: func() { finish(n) }}
				t.after(n.check, n.source.check)
				for _, own := range n.actions {
					t.after(own)
				}
				for _, a := range n.takes() {
					t.after(behind.source(n, a)...)
				}
				tasks = append(tasks, t)
			}
		}
	}
	for _, p := range order {
		for _, d := range importers[p] {
			nodes[p].parse.after(nodes[d].parse)
		}
	}
	// Only the graph refers to the tasks from here on, and lets go of those done.
	for _, n := range nodes {
		n.actions = nil
	}
	execute(append(tasks, separateReruns(o.Reruns, actionTasks)...), procs)
	res.Errors = append(res.Errors, factErrors(order, nodes)...)
	res.Failed = failedAnalyzers(order, nodes, enabled)
	if o.ExportFacts {
		res.Facts = map[*load.Package][]byte{}
		// In dependency order: gob numbers types in the order it first
		// meets them, so map order would change the bytes between runs.
		for _, p := range order {
			n := nodes[p]
			if len(n.run)+len(n.takes()) == 0 || n.unit.Types == nil || n.of != nil {
				continue
			}
			data, _, err := encodeFacts(n)
			if err != nil {
				res.Errors = append(res.Errors, err)
				continue
			}
			res.Facts[p] = data
		}
	}
	demand.keepAnswers(nodes)
	return res
}

func failedAnalyzers(order []*load.Package, nodes map[*load.Package]*node, enabled map[*analysis.Analyzer]bool) []*analysis.Analyzer {
	seen := map[*analysis.Analyzer]bool{}
	var out []*analysis.Analyzer
	for _, p := range order {
		n := nodes[p]
		// An analyzer is skipped on a package that does not type-check.
		if !n.root || n.unit.Untyped() {
			continue
		}
		for a, failed := range n.failed {
			if o := n.original(a); failed && enabled[a] && !seen[o] {
				seen[o] = true
				out = append(out, o)
			}
		}
	}
	return out
}

// heights gives each package an estimate of the work that waits for it, its own
// included: the length of the longest import chain from a root down to it, and
// the size of the roots on the way. The scheduler starts what has the most
// behind it first. By the length alone, a root that nothing imports came last,
// and the check of one with megabytes of tables was then left to run by itself.
//
// What imports a package waits for the source of its facts too. All analyzers
// of a source count as that urgent, not only those with facts: its SSA form
// stays in memory until the last analyzer that reads it is done.
func heights(order []*load.Package, nodes map[*load.Package]*node, sources *load.Sources) map[*load.Package]int {
	h := map[*load.Package]int{}
	for _, p := range slices.Backward(order) {
		n := nodes[p]
		if n.root {
			h[p] += sourceSize(p, sources) / heightBytes
		}
		if n.source != nil {
			q := n.source.unit.Pkg
			h[q] = max(h[q], h[p])
		}
		for _, dep := range p.Imports {
			if nodes[dep] != nil {
				h[dep] = max(h[dep], h[p]+1)
			}
		}
	}
	return h
}

// heightBytes is how much source of a root counts as one more import.
const heightBytes = 128 << 10

func sourceSize(p *load.Package, sources *load.Sources) int {
	size := 0
	for _, name := range p.Sources {
		_, info, ok := sources.Stamped(name)
		if !ok {
			var err error
			if info, err = os.Stat(name); err != nil {
				continue
			}
		}
		size += int(info.Size())
	}
	return size
}

func runAction(o Options, n *node, a *analysis.Analyzer, byTypes *sync.Map, enabled map[*analysis.Analyzer]bool, slow *slowRuns) (diags []Diagnostic, err error) {
	u := n.unit
	if n.factless || n.skipped || u.Mode == check.ModeDecl && n.bodyOnly[a] {
		return nil, nil
	}
	// The analyzer itself for a copy of a rerun: its Run may be another one
	// than when the copy was made, and its facts are kept under it.
	self, rerun := a, 0
	if rc := n.reruns[a]; rc != nil {
		self, rerun = rc.orig, rc.rerun
	}
	n.mu.Lock()
	skip := (u.Untyped() && !a.RunDespiteErrors) || slices.ContainsFunc(a.Requires, func(r *analysis.Analyzer) bool { return n.failed[n.requirement(a, r)] })
	if skip {
		n.failed[a] = true
	}
	resultOf := make(map[*analysis.Analyzer]any, len(a.Requires))
	for _, r := range a.Requires {
		resultOf[r] = n.results[n.requirement(a, r)]
	}
	// A view of a root that sees all its files gives the original's result, and
	// so does a copy that takes what is the same as for the original.
	orig := n.like(a)
	alias := orig != nil && n.files == nil
	if n.twins[a] != nil {
		n.differs[a] = slices.ContainsFunc(a.Requires, func(r *analysis.Analyzer) bool { return n.differs[n.requirement(a, r)] })
		alias = n.exact.shares[a] && !n.differs[a]
	}
	var aliased any
	if alias {
		skip = skip || n.failed[orig]
		aliased = n.results[orig]
	}
	n.mu.Unlock()
	if !skip {
		report := func(d analysis.Diagnostic) {
			if n.root && enabled[a] {
				diags = append(diags, Diagnostic{Analyzer: self, Rerun: rerun, Diagnostic: d})
			}
		}
		pass := newPass(o, n, self, byTypes, resultOf, report)
		if rerun > 0 {
			pass.ExportObjectFact = func(types.Object, analysis.Fact) {}
			pass.ExportPackageFact = func(analysis.Fact) {}
		}
		if n.local[self] && n.files != nil {
			pass.Files = n.files
		}
		var result any
		watched := u.Pkg
		if n.of != nil {
			watched = n.of.unit.Pkg
		}
		done := slow.watch(self, watched)
		if alias {
			result = aliased
		} else {
			run := func(context.Context) { result, err = runAnalyzer(self, pass) }
			var labels []string
			if o.Labels {
				labels = append(labels, "analyzer", n.original(a).Name)
			}
			if w := n.works[a]; w != nil {
				run = o.Timer.timed(n, a, pass, run)
				if o.Timer.From.IsZero() { // else there is no profile of the whole run
					labels = append(labels, workLabel, w.label)
				}
			}
			if len(labels) > 0 {
				pprof.Do(context.Background(), pprof.Labels(labels...), run)
			} else {
				run(context.Background())
			}
		}
		done()
		n.share(a)
		n.mu.Lock()
		if err != nil {
			n.failed[a] = true
		} else if n.consumers[a] > 0 {
			n.results[a] = result
		}
		reported := n.failed[n.twins[a]]
		n.mu.Unlock()
		if err != nil {
			if n.root && !reported {
				if p, ok := err.(*PanicError); ok {
					p.Package, p.Analyzer = u.Pkg.ID, n.original(a)
				} else {
					err = fmt.Errorf("%s: %s: %w", u.Pkg.ID, n.original(a).Name, err)
				}
			} else {
				err = nil
			}
		}
	}
	n.mu.Lock()
	used := a.Requires
	if orig != nil {
		used = append(slices.Clone(used), orig)
	}
	for _, r := range used {
		if r != orig {
			r = n.requirement(a, r)
		}
		// The last consumer of a result releases it: IR in particular is
		// large and nothing outside the package reads it.
		if n.consumers[r]--; n.consumers[r] == 0 {
			delete(n.results, r)
		}
	}
	n.mu.Unlock()
	return diags, err
}

// done records an analyzer task as finished, and reports whether it was
// the last. It drops a dependency's syntax and type information then;
// importers need only its types.Package and facts.
func (n *node) done(diags []Diagnostic) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.diags = append(n.diags, diags...)
	if n.remaining--; n.remaining > 0 {
		return false
	}
	if !n.root {
		n.unit.Release()
	}
	return true
}

// release takes one from the readers of a root, and drops what they read after the
// last one.
func (n *node) release() {
	if n.root && n.readers.Add(-1) == 0 {
		n.unit.Release()
		n.files = nil
	}
}

// PanicError is a panic of an analyzer on a package.
type PanicError struct {
	Package      string
	Analyzer     *analysis.Analyzer
	Value, Stack string
}

func (e *PanicError) Error() string {
	return fmt.Sprintf("%s: %s: panic: %s\n%s", e.Package, e.Analyzer.Name, e.Value, e.Stack)
}

func runAnalyzer(a *analysis.Analyzer, pass *analysis.Pass) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 8<<10)
			buf = buf[:runtime.Stack(buf, false)]
			err = &PanicError{Value: fmt.Sprint(r), Stack: string(buf)}
		}
	}()
	return a.Run(pass)
}

func newPass(o Options, n *node, a *analysis.Analyzer, byTypes *sync.Map, resultOf map[*analysis.Analyzer]any, report func(analysis.Diagnostic)) *analysis.Pass {
	u := n.unit
	var module *analysis.Module
	if m := u.Pkg.Module; m != nil {
		module = &analysis.Module{Path: m.Path, Version: m.Version, GoMod: m.GoMod, GoVersion: m.GoVersion}
		// The form go test gives a rule, which go/version takes: "go1.25".
		if m.GoVersion != "" {
			module.GoVersion = "go" + m.GoVersion
		}
	}
	owner := func(pkg *types.Package) *node {
		if pkg == u.Types {
			return n
		}
		if v, ok := byTypes.Load(pkg); ok {
			return v.(*node)
		}
		return nil
	}
	// compare notes in n.differs when a copy reads another fact about on than
	// its twin does, whose runs on n and all that n imports are over.
	compare := func(on *node, read func(a *analysis.Analyzer) (analysis.Fact, bool)) {
		twin := n.twins[a]
		if twin == nil || on == n {
			return
		}
		f, ok := read(a)
		if g, had := read(twin); had != ok || !reflect.DeepEqual(f, g) {
			n.setDiffers(a)
		}
	}
	pass := &analysis.Pass{
		Analyzer:     n.exact.original(a),
		Fset:         o.Fset,
		Files:        u.Files,
		OtherFiles:   u.Pkg.OtherFiles,
		IgnoredFiles: u.Pkg.Ignored,
		Pkg:          u.Types,
		TypesInfo:    u.Info,
		TypesSizes:   o.Sizes,
		TypeErrors:   u.TypeErrors,
		Module:       module,
		ResultOf:     resultOf,
		Report:       report,
		ReadFile:     o.ReadFile,
	}
	pass.ImportObjectFact = func(obj types.Object, fact analysis.Fact) bool {
		if obj == nil || obj.Pkg() == nil {
			return false
		}
		on := owner(obj.Pkg())
		if on == nil {
			return false
		}
		read := func(a *analysis.Analyzer) (analysis.Fact, bool) {
			f, ok := on.readFacts(n, a).obj[objKey{obj, reflect.TypeOf(fact)}]
			if !ok && on != n && n.onDemand.eligible(a, on) {
				return n.ask(a, on, obj, fact)
			}
			return f, ok
		}
		compare(on, read)
		f, ok := read(a)
		if ok {
			reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(f).Elem())
		}
		return ok
	}
	pass.ExportObjectFact = func(obj types.Object, fact analysis.Fact) {
		if obj.Pkg() != u.Types {
			panic(fmt.Sprintf("%s: exporting a fact for %s, which belongs to another package", a.Name, obj))
		}
		n.facts[a].own.obj[objKey{obj, reflect.TypeOf(fact)}] = fact
	}
	pass.ImportPackageFact = func(pkg *types.Package, fact analysis.Fact) bool {
		on := owner(pkg)
		if on == nil {
			return false
		}
		read := func(a *analysis.Analyzer) (analysis.Fact, bool) {
			f, ok := on.readFacts(n, a).pkg[reflect.TypeOf(fact)]
			return f, ok
		}
		compare(on, read)
		f, ok := read(a)
		if ok {
			reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(f).Elem())
		}
		return ok
	}
	pass.ExportPackageFact = func(fact analysis.Fact) {
		n.facts[a].own.pkg[reflect.TypeOf(fact)] = fact
	}
	pass.AllObjectFacts = func() []analysis.ObjectFact {
		n.setDiffers(a)
		var out []analysis.ObjectFact
		for _, on := range n.visible(owner) {
			for k, f := range on.readFacts(n, a).obj {
				out = append(out, analysis.ObjectFact{Object: k.obj, Fact: f})
			}
		}
		return out
	}
	pass.AllPackageFacts = func() []analysis.PackageFact {
		n.setDiffers(a)
		var out []analysis.PackageFact
		for _, on := range n.visible(owner) {
			for _, f := range on.readFacts(n, a).pkg {
				out = append(out, analysis.PackageFact{Package: on.unit.Types, Fact: f})
			}
		}
		return out
	}
	return pass
}

// readFacts returns the facts about n that a run of a on reader reads.
func (n *node) readFacts(reader *node, a *analysis.Analyzer) factSet {
	e := n.facts[a]
	switch {
	case e == nil:
		return factSet{}
	case n == reader:
		return e.own
	}
	if n.source != nil {
		n.take(a)
	}
	return *e.shared
}

// prereqs returns the runs of a that a run on p waits for. A pass
// reads the facts of every package it can see, through imports that run
// no analyzers too (a module dependency that imports a root), so these are
// the nearest runs of a on every import path, not only on direct imports.
type factRuns struct {
	nodes map[*load.Package]*node
	// below holds, for a package that does not run an analyzer, the
	// nearest runs of it among the package's imports; most dependencies
	// run no fact analyzers, and walking them again for every root and
	// analyzer took tens of milliseconds.
	below map[factKey][]*task
}

type factKey struct {
	p *load.Package
	a *analysis.Analyzer
}

func newFactRuns(nodes map[*load.Package]*node) *factRuns {
	return &factRuns{nodes: nodes, below: map[factKey][]*task{}}
}

func (r *factRuns) prereqs(p *load.Package, a *analysis.Analyzer) []*task {
	var out []*task
	seen := map[*task]bool{}
	add := func(ts ...*task) {
		for _, t := range ts {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	for _, dep := range p.Imports {
		dn := r.nodes[dep]
		if dn == nil {
			continue
		}
		if t := dn.actions[a]; t != nil {
			add(t)
			continue
		}
		if ts := r.source(dn, a); ts != nil {
			add(ts...)
			continue
		}
		k := factKey{dep, a}
		below, ok := r.below[k]
		if !ok {
			below = r.prereqs(dep, a)
			r.below[k] = below
		}
		add(below...)
	}
	return out
}

// visible lists the package itself and every package it imports,
// transitively, that ran analyzers.
func (n *node) visible(owner func(*types.Package) *node) []*node {
	out := []*node{n}
	seen := map[*types.Package]bool{n.unit.Types: true}
	var walk func(p *types.Package)
	walk = func(p *types.Package) {
		for _, imp := range p.Imports() {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if on := owner(imp); on != nil {
				out = append(out, on)
			}
			walk(imp)
		}
	}
	walk(n.unit.Types)
	return out
}

// readSources reads files once for a test before parsing, and returns
// their contents with a ReadFile that serves them to the parser; a file
// that fails to read is left to the parser to report.
func readSources(names []string, readFile func(string) ([]byte, error)) ([][]byte, func(string) ([]byte, error)) {
	srcs := make([][]byte, 0, len(names))
	byName := make(map[string][]byte, len(names))
	for _, name := range names {
		if b, err := readFile(name); err == nil {
			srcs = append(srcs, b)
			byName[name] = b
		}
	}
	return srcs, func(name string) ([]byte, error) {
		if b, ok := byName[name]; ok {
			return b, nil
		}
		return readFile(name)
	}
}
