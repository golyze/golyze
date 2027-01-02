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
	"cmp"
	"context"
	"errors"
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

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/readers"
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
	// StdTypes returns what reads the export data of a standard library package,
	// at the same time as others, or nil. A package with export data, and no facts to compute, is read
	// from it instead of being parsed and checked.
	StdTypes func(p *load.Package) func() ([]byte, error)
	// StoredTypes has the types of packages of other modules from earlier runs, or is nil.
	StoredTypes *StoredTypes
	// Skip reports whether the diagnostics in a root's file are dropped
	// whatever they are. Local analyzers do not see such a file, unless it
	// holds a line directive.
	Skip func(*ast.File) bool
	// GoRules are analyzers that golyze does not know. One that ends its goroutine fails
	// as one that panics does.
	GoRules []*analysis.Analyzer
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
	// identifies their content across processes, but for what ObjectFacts has.
	Facts       []byte
	FactsDigest [32]byte
	// ObjectFacts has, by name, what an importer reads only when it refers to the object.
	ObjectFacts []ObjectFacts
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
	export     func() ([]byte, error) // see Options.StdTypes
	exported   []byte                 // what export read
	fromExport bool
	// stored: the types are from Options.StoredTypes. checked is the node of the same
	// package with types from its source, whose again is set, once bodies are read.
	stored    bool
	known     bool // to Options.StoredTypes
	againOnce sync.Once
	checked   *node
	again     bool
	unit      *check.Unit
	root      bool
	listsPure bool // see listsPure
	run       []*analysis.Analyzer
	// deps and instead are of the plan for a package that is imported.
	deps    *depPlan
	instead map[*analysis.Analyzer]*analysis.Analyzer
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
	hasGiven   bool // Options.Facts has the package

	// On roots, when Options.Skip is set: views holds the copy of each
	// view, copyOf the reverse, and local the analyzers that take views'
	// copies (the local ones and the copies). files are the files they
	// see, when Skip matched some; nil means all of them.
	views, copyOf map[*analysis.Analyzer]*analysis.Analyzer
	local         map[*analysis.Analyzer]bool
	ofRules       map[*analysis.Analyzer]bool // the Go rules and what they require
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
	// callsTo has the functions that the package refers to, and callFacts what the
	// analyzers of entryPerFunction read about them.
	callsTo   func() map[*types.Package][]*types.Func
	callFacts map[*node]func() analysis.Fact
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
	e := newExecution(g, o)
	e.procs = procs
	for _, packages := range [][]*load.Package{o.Roots, o.Compute, o.Maybe} {
		for _, p := range packages {
			e.mark(p)
		}
	}
	e.importers = planPrune(e.order, e.nodes, slices.Concat(o.Roots, o.Compute, e.readByCalls()), o.Prune)
	e.height = heights(e.order, e.nodes, g.Sources)
	if o.Finished != nil {
		fixFactTypeIDs(e.withFacts)
	}
	e.behind = newFactRuns(e.nodes)
	e.answer()
	e.start = time.Now()
	for _, p := range e.order {
		e.schedule(p)
	}
	for _, p := range e.order {
		for _, d := range e.importers[p] {
			e.nodes[p].parse.after(e.nodes[d].parse)
		}
	}
	// Only the graph refers to the tasks from here on, and lets go of those done.
	for _, n := range e.nodes {
		n.actions = nil
	}
	tasks := append(e.tasks, separateReruns(o.Reruns, e.actionTasks)...)
	e.tasks, e.actionTasks = nil, nil
	execute(tasks, procs)
	e.res.Errors = append(e.res.Errors, factErrors(e.order, e.nodes)...)
	e.res.Failed = failedAnalyzers(e.order, e.nodes, e.enabled)
	if o.ExportFacts {
		e.exportFacts()
	}
	e.demand.keepAnswers(e.nodes)
	e.keepTypes()
	return e.res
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
	if n.factless || n.skipped || u.Mode == check.ModeDecl && n.deps.bodyOnly[a] {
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
		if orig := n.published(a); readers.Wanted(orig) {
			readers.Tell(resultOf, pass.Analyzer, n.readersOf(orig))
		}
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
			labeled := func() { run(context.Background()) }
			if len(labels) > 0 {
				labeled = func() { pprof.Do(context.Background(), pprof.Labels(labels...), run) }
			}
			if n.ofRules[n.published(a)] {
				err = errGoexit // unless it returns
				inGoroutine(labeled)
			} else {
				labeled()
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
		switch {
		case err == nil:
		case reported, !n.root && u.FakesC(): // analyzers do not expect expressions without a type
			err = nil
		default:
			err = &AnalyzerError{Package: watched, Dependency: !n.root, Analyzer: n.original(a), Err: err}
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

// readersOf lists the analyzers that run on n and require a, directly or not.
func (n *node) readersOf(a *analysis.Analyzer) readers.List {
	run := make([]*analysis.Analyzer, len(n.run))
	for i, b := range n.run {
		run[i] = n.published(b)
	}
	reads := map[*analysis.Analyzer]bool{a: true}
	var out readers.List
	for _, b := range Closure(run) { // requirements first
		if b != a && slices.ContainsFunc(b.Requires, func(r *analysis.Analyzer) bool { return reads[r] }) {
			reads[b] = true
			out = append(out, b)
		}
	}
	return out
}

// published is the analyzer that a is any kind of copy of, or else a.
func (n *node) published(a *analysis.Analyzer) *analysis.Analyzer {
	a = n.original(a)
	return cmp.Or(n.copyOf[a], a)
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

// AnalyzerError says that an analyzer failed on a package.
type AnalyzerError struct {
	Package *load.Package
	// Dependency: the package is no root, so the analyzer ran for its facts alone.
	Dependency bool
	Analyzer   *analysis.Analyzer
	Err        error // a *PanicError when it panicked
}

func (e *AnalyzerError) Error() string {
	return fmt.Sprintf("%s: %s: %s", e.Package.ID, e.Analyzer.Name, e.Err)
}

func (e *AnalyzerError) Unwrap() error { return e.Err }

// PanicError is a panic of an analyzer.
type PanicError struct{ Value, Stack string }

func (e *PanicError) Error() string { return fmt.Sprintf("panic: %s\n%s", e.Value, e.Stack) }

// errGoexit is the failure of a Go rule that neither returned nor panicked.
var errGoexit = errors.New("it ended its goroutine instead of returning: runtime.Goexit does, and so does FailNow of a testing.T")

// inGoroutine runs f in a goroutine of its own and waits for its end. runtime.Goexit in f
// would otherwise end the caller, and the run would wait for it forever.
func inGoroutine(f func()) {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f()
	}()
	<-ended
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
			a = cmp.Or(on.instead[a], a)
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
			if !ok && on != n && hasEntries(a) && n.onDemand.eligible(a, on) {
				return n.askCalls(a, on, fact)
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
	pass.ExportPackageFact = func(fact analysis.Fact) {
		n.facts[a].own.pkg[reflect.TypeOf(fact)] = fact
	}
	pass.AllObjectFacts = func() []analysis.ObjectFact {
		n.setDiffers(a)
		on := []*node{n}
		if n.root || !listsForResult[factType(a)] || n.taken(a) {
			on = n.visible(owner)
		}
		sets, size := make([]factSet, len(on)), 0
		for i, on := range on {
			sets[i] = on.readFacts(n, a)
			size += len(sets[i].obj)
		}
		out := make([]analysis.ObjectFact, 0, size)
		for _, s := range sets {
			for k, f := range s.obj {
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
		if t := dn.actions[dn.instead[a]]; t != nil {
			add(t) // and what a runs on below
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

// taken reports whether an analyzer that runs on n takes the result of a.
func (n *node) taken(a *analysis.Analyzer) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.consumers[a] > 0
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
