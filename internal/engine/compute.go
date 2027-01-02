package engine

import (
	"encoding/gob"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// computation decides the packages of a run: it takes the result of each from the cache,
// or computes it.
//
// A package is computed when it has no entry. One with an entry waits for its
// dependencies, and its entry is used if they kept their API and facts. So the packages
// are computed in waves, each of which makes others ready.
type computation struct {
	o    Options
	logf func(string, ...any)
	far  *progress

	g     *load.Graph
	fset  *token.FileSet
	pre   *check.Preparse
	build cache.Key // of the build, for the keys of the packages
	sizes types.Sizes
	ft    *files
	store *cache.Store // or nil

	// ed has the edited files, and placed the packages that have one.
	ed     *edited
	placed map[*load.Package]bool

	// configs are the rules of this golyze, and linted the packages that it lints.
	configs   *scope
	linted    []*load.Package
	roots     map[*load.Package]bool // linted
	analyzers []*analysis.Analyzer
	std       *standardLibrary

	// order has every package that the run touches, each after those that it imports.
	order []*load.Package
	state map[*load.Package]*pkgState
	// goModInKey: a rule reads go.mod.
	goModInKey bool
	again      *reruns
	cut        *refCutoff
	proc       *report.Processor
	cannot     unreadable

	// writes are those to the cache that go on beside the run. writeSem bounds them: a
	// thousand at once into the cache's few directories took longer than the same writes a
	// few at a time (APFS serializes changes to a directory).
	writes   sync.WaitGroup
	writeSem chan struct{}

	// timer times the rules, if anything does.
	timer *driver.Timer
	waves int // so far
	// res gets the errors, the failed rules and the times.
	res *Result
}

// prepare sets the fields that follow from the others.
func (c *computation) prepare() {
	c.roots = map[*load.Package]bool{}
	for _, p := range c.linted {
		c.roots[p] = true
	}
	c.order = needed(c.linted)
	c.state = make(map[*load.Package]*pkgState, len(c.order))
	c.goModInKey = readsGoMod(c.configs.checks)
	c.again = newReruns(c.configs, c.linted)
	c.writeSem = make(chan struct{}, 8)
	c.proc = &report.Processor{Generated: report.GeneratedStrict, Fset: c.fset, ReadFile: c.o.read}
	if c.o.Held {
		c.proc.Generated = report.GeneratedOff
	}
}

// lookUp finds the entries of the packages in the cache.
func (c *computation) lookUp() {
	factsKey, rootKey := c.configs.keys(c.o)
	var lookups sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, lookupLimit)
	for _, p := range c.order {
		st := &pkgState{}
		c.state[p] = st
		_, shipped := c.std.factsOf(p, c.roots[p])
		if shipped && c.std.complete() {
			// The bundle is fixed per toolchain, so its key stands for
			// both the API and the facts.
			st.decided, st.bundled = true, true
			st.surface.API = cache.NewHasher("stdapi").String(c.std.bundle.Key).String(p.ID).Sum()
			st.facts.Digest = st.surface.API
			st.outcome.Standing = presumed
			continue
		}
		cfgKey := factsKey
		if c.roots[p] {
			cfgKey = rootKey(p)
		}
		lookups.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			src, ok := sourceHash(p, c.g, c.ft, c.goModInKey, c.o.checkout)
			k := pkgKey(p, cfgKey, c.build, src, c.roots[p], shipped)
			var e *cachedPackage
			if ok {
				if e = c.stored(p, k); e == nil && c.o.checkout.dir != "" {
					e = c.stored(p, c.o.checkout.key(k, true))
				}
			}
			mu.Lock()
			st.key, st.entry = k, e
			if !ok {
				st.key = cache.Key{}
			}
			mu.Unlock()
		})
	}
	lookups.Wait()
	c.logf("looked up %d packages", len(c.order))
}

// stored returns the entry of a package under k, or nil if it does not hold whatever the
// dependencies are.
func (c *computation) stored(p *load.Package, k cache.Key) *cachedPackage {
	e := readEntry(c.store, k)
	switch {
	case e == nil, !load.SameHeaders(e.Headers), e.Config != (cache.Key{}) && e.Config != c.configs.wholeKey(p):
		return nil
	// It does not have the errors, which say what a fix broke.
	case e.outcome.Standing == incomplete && c.roots[p] && !c.ed.none():
		return nil
	}
	e.moveTo(c.o.checkout.dir)
	return e
}

// run computes what the cache does not have.
func (c *computation) run() error {
	reruns, required := c.again.driver()
	if len(reruns) > 0 {
		c.logf("options differ between files: checks run with up to %d sets of options", len(reruns)+1)
	}
	c.cut = newRefCutoff(c.order, c.state, c.g.ModCache(), slices.ContainsFunc(c.configs.checks, func(chk *linters.Check) bool { return chk.FindsByName }), goRuleHeld(c.configs.checks), goRuleFollows(c.configs.checks), &declarations{fset: c.fset, read: func(name string) ([]byte, error) {
		b, err := c.o.read(name)
		c.ft.verifyHashed(name)
		return b, err
	}}, c.logf)
	if c.cut.wide {
		c.logf("Go rules may look up what the source does not refer to, so every API change of a dependency and every edit of go.mod checks a package again: %s", heldReasons())
	}
	alone, reasons := statefulGroups(c.configs.checks)
	for _, why := range reasons {
		c.logf("%s", why)
	}
	if c.store != nil {
		// Entries are written while facts are encoded, and gob numbers a type
		// when it first encodes it. Numbered here, theirs cannot shift those of
		// the types a fact's own GobEncode uses (inline's), whose bytes are digested.
		_ = gob.NewEncoder(io.Discard).Encode(entryRest{})
		_ = gob.NewEncoder(io.Discard).Encode([]storedFix{})
	}
	settings := driver.Options{
		Fset: c.fset, Preparse: c.pre, ReadFile: c.o.read, Sizes: c.sizes, Procs: c.o.Procs, Analyzers: c.analyzers, Select: c.configs.selection(), Labels: c.o.Labels,
		Slow: slowWarning(c.o.Warn, c.configs.checks), SlowAfter: SlowAfter,
		Reruns: reruns, RerunRequired: required, Alone: alone,
		// A Go rule that looks a name up must not find a package empty.
		Prune:  !c.cut.far(),
		Refers: c.cut.records,
		// The processor drops every diagnostic in these files.
		Skip: ast.IsGenerated, GoRules: GoRules, Local: linters.Local(), Views: linters.Views(),
		// Export data leaves out what importers cannot reach, and a rule that
		// looks past the references would miss it.
		StdTypes: func(p *load.Package) func() ([]byte, error) { return c.std.typesOf(p, c.cut.far()) },
		StdFacts: func(p *load.Package) ([]byte, bool) { return c.std.factsOf(p, c.roots[p]) },
		Shipped:  c.std.has,
		Facts: func(p *load.Package) ([]byte, bool) {
			// With its facts at hand, a dependency is checked without function bodies. A type
			// error in one, which an earlier wave saw, would then not reach the importers.
			if st := c.state[p]; st != nil && st.decided && st.wrong == "" && st.outcome.Standing != unreferenced {
				return st.facts.Encoded, true
			}
			return nil, false
		},
	}
	settings.StoredTypes = c.storedTypes()
	if c.store != nil {
		settings.Answers, settings.KeepAnswers = c.answers, c.keepAnswers
	}
	importers := newImportersOfUnparsed(c.order, c.linted, c.state)
	for {
		misses := c.next(importers.compute())
		if len(misses) == 0 {
			return nil
		}
		if err := c.compute(misses, settings); err != nil {
			return err
		}
		importers.after(misses)
	}
}

// next decides the packages whose dependencies are decided and whose entry holds, and
// returns those to compute now, misses among them.
func (c *computation) next(misses []*load.Package) []*load.Package {
	for _, p := range c.order {
		st := c.state[p]
		if st.decided || st.miss {
			continue
		}
		ready := true
		for _, d := range st.depList(p) {
			if !c.state[d].decided {
				ready = false
			}
		}
		ready = ready && (st.entry == nil || c.cut.readable(p, st.entry))
		switch {
		case ready && (c.holds(p) || c.bringBack(p)):
			st.decided = true
			st.surface, st.facts, st.outcome = st.entry.Surface, st.entry.Facts, st.entry.outcome
			// The entry can be from before a module that only its bodies use had this version.
			if k, ok := c.cut.frozen.key(p); ok {
				st.surface = surface{API: k}
			}
			c.configs.relevel(st.outcome.Issues, p)
			c.configs.relevel(st.outcome.Suppressed, p)
			if st.rewrite && c.store != nil {
				e := st.entry.pkgEntry
				e.Deps, e.Refs = depRefs(p, c.state), st.refs
				c.write(p, st.key, e, st.outcome, nil)
			}
		case ready || st.entry == nil:
			if os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
				c.logf("miss %s: %s", p.ID, c.whyMissed(p))
			}
			st.miss = true
			misses = append(misses, p)
		}
	}
	if len(misses) == 0 {
		return nil
	}
	if c.cut.wide {
		misses = append(misses, c.cut.importersOf(misses, c.order)...)
	}
	// A waiting package that a computed one imports is computed with
	// it: its types and facts are needed now.
	inWave := map[*load.Package]bool{}
	for _, p := range misses {
		inWave[p] = true
	}
	for _, p := range slices.Backward(c.order) {
		if !inWave[p] {
			continue
		}
		for _, d := range c.state[p].depList(p) {
			if st := c.state[d]; !st.decided && !inWave[d] {
				st.miss = true
				inWave[d] = true
				misses = append(misses, d)
			}
		}
	}
	// So is one that has to be computed whatever becomes of the packages that it waits
	// for, when all of these are in the wave. A wave of its own would check again what it
	// imports.
	for _, p := range c.order {
		st := c.state[p]
		if inWave[p] {
			c.cut.move(p)
		}
		if st.decided || st.miss || slices.ContainsFunc(st.depList(p), func(d *load.Package) bool { return !c.state[d].decided && !inWave[d] }) {
			continue
		}
		if c.cut.missesFor(p) {
			st.miss = true
			inWave[p] = true
			misses = append(misses, p)
			c.cut.move(p)
		}
	}
	return misses
}

// holds reports whether the entry of a package is right for the dependencies as they are.
func (c *computation) holds(p *load.Package) bool {
	e := c.state[p].entry
	return (valid(e, depRefs(p, c.state)) || c.cut.validThroughRefs(p)) && c.cut.stillShown(e) && c.cut.stillRead(p, e)
}

// bringBack looks for an entry that another one replaced, and reports whether it holds.
// Without them, each switch between two branches would compute again what depends on the
// packages that differ.
func (c *computation) bringBack(p *load.Package) bool {
	st := c.state[p]
	if st.entry == nil {
		return false
	}
	deps, last := depRefs(p, c.state), st.entry
	holds := func(e *cachedPackage) bool {
		if e == nil {
			return false
		}
		st.entry, st.rewrite = e, false
		if c.holds(p) {
			return true
		}
		st.entry = last
		return false
	}
	for _, own := range []bool{false, true} {
		if own && c.o.checkout.dir == "" {
			break
		}
		key := c.o.checkout.key(st.key, own)
		if own != last.Own && holds(c.stored(p, key)) {
			return true
		}
		now := replacedKey(key, deps)
		if !holds(c.stored(p, now)) {
			continue
		}
		c.writes.Go(func() {
			c.writeSem <- struct{}{}
			defer func() { <-c.writeSem }()
			if own == last.Own {
				_ = c.store.Move(cache.Package, key, replacedKey(key, last.Deps))
			}
			_ = c.store.Move(cache.Package, now, key)
		})
		return true
	}
	return false
}

// whyMissed says why the entry of a package is not used.
func (c *computation) whyMissed(p *load.Package) string {
	e := c.state[p].entry
	if e == nil {
		return "no entry"
	}
	why, now := "deps changed:", depRefs(p, c.state)
	if len(now) != len(e.Deps) {
		return why + " list"
	}
	for i := range now {
		if now[i].API != e.Deps[i].API {
			why += " api:" + now[i].ID
		}
		if now[i].FactsDigest != e.Deps[i].FactsDigest {
			why += " facts:" + now[i].ID
		}
	}
	if !c.cut.stillRead(p, e) {
		why += " bodies"
	}
	return why
}

// compute runs the driver on the packages of a wave.
func (c *computation) compute(misses []*load.Package, settings driver.Options) error {
	c.waves++
	w := newWave(misses, c)
	if c.far != nil {
		decided := 0
		for _, p := range c.order {
			if c.state[p].decided {
				decided++
			}
		}
		c.far.set(decided, len(c.order))
		// To find out who needs what costs a run on a few packages more than it tells.
		if !c.o.Timing && len(misses) >= timedFrom {
			c.timer = &c.res.Times.timer
		}
	}
	var roots []*load.Package
	for _, p := range misses {
		if c.roots[p] {
			roots = append(roots, p)
		}
	}
	settings.Timer, settings.Roots = c.timer, roots
	settings.Compute, settings.Maybe = c.divide(w, misses, roots)
	settings.Finished = func(f driver.Finished) {
		w.done(f)
		if w.in[f.Unit.Pkg] {
			c.far.one()
		}
	}
	settings.Parsed = func(p *load.Package) {
		// finish verifies the others, whose analyzers can read them later.
		if !w.in[p] {
			c.ft.verify(hashedFiles(p, c.g, false), nil)
		}
	}
	dr := driver.Run(c.g, settings)
	if err := c.g.WaitCgo(); err != nil {
		return err
	}
	if len(settings.Reruns) > 0 {
		c.again.restore()
		if c.again.err != nil {
			return &ConfigError{c.again.err}
		}
	}
	if err := c.cannot.err(); err != nil {
		return err
	}
	skipped := 0
	for _, p := range misses {
		if c.state[p].outcome.Standing == unreferenced {
			skipped++
		}
	}
	c.logf("wave %d: computed %d packages (%d linted, %d skipped), checks done at %dms", c.waves, len(misses)-skipped, len(roots), skipped, dr.CheckDone.Milliseconds())
	if c.o.Timing {
		for _, p := range roots {
			c.res.Times.timed[timePackage(p)] = true
		}
		if c.o.Log != nil {
			logSpent(c.o.Log, dr)
		}
	}
	c.res.Errors = append(c.res.Errors, dr.Errors...)
	for _, a := range dr.Failed {
		for _, chk := range rulesOf(c.configs.checks, a) {
			c.res.Failed = append(c.res.Failed, chk.ID())
		}
	}
	for _, p := range misses {
		c.state[p].decided = true
		c.res.Errors = append(c.res.Errors, c.state[p].unshown...)
	}
	// The variants of a package report the same.
	c.res.Errors = distinctErrors(c.res.Errors)
	return nil
}

// divide tells the packages of a wave that are no roots apart: those to compute, and
// those that may turn out to be referred to only by bodies, which the driver then skips.
func (c *computation) divide(w *wave, misses, roots []*load.Package) (compute, maybe []*load.Package) {
	// Below a root of the wave, one is skipped unless a package of a later wave waits
	// for it.
	reach := map[*load.Package]bool{}
	later := map[*load.Package]bool{}
	var walk func(p *load.Package)
	walk = func(p *load.Package) {
		if reach[p] {
			return
		}
		reach[p] = true
		for _, d := range deps(p) {
			walk(d)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	for _, p := range c.order {
		if st := c.state[p]; !st.decided && !w.in[p] {
			for _, d := range st.depList(p) {
				later[d] = true
			}
		}
	}
	for _, p := range misses {
		switch {
		case c.roots[p]:
		case reach[p] && !later[p]:
			maybe = append(maybe, p)
		default:
			compute = append(compute, p)
		}
	}
	return compute, maybe
}

// finish runs once per package of a wave, as soon as the driver finished it, several at
// a time.
func (c *computation) finish(p *load.Package, f driver.Finished) finished {
	c.cannot.add(f.Unit, c.g.Toolchain, c.fset)
	if !f.Skipped {
		c.ft.verify(hashedFiles(p, c.g, c.goModInKey), f.Unit.Texts)
	}
	for _, d := range f.Asked {
		c.ft.verify(hashedFiles(d, c.g, c.goModInKey), nil)
	}
	st := c.state[p]
	st.pruned, st.deps = f.Pruned, f.Kept
	st.unparsed = !f.Skipped && (f.Unit.Types == nil || len(f.Unit.ParseErrors) > 0)
	st.facts = newFactSet(f)
	if c.placed[p] {
		st.errors = append(c.ed.typeErrors(c.fset, f.Unit.TypeErrors), c.ed.newer(c.fset, f.Unit)...)
	} else if c.roots[p] && !c.ed.none() {
		st.errors = c.ed.typeErrors(c.fset, f.Unit.TypeErrors)
	}
	own := finished{Finished: f, unsettled: c.cut.finish(p, f)}
	if c.roots[p] {
		own.suppressions = c.configs.readSuppressions(c.o, f.Unit, c.fset)
	}
	return own
}

// report runs once per package of a wave, before it settles, one at a time.
func (c *computation) report(p *load.Package, f finished) outcome {
	out := outcome{Standing: analyzed}
	if f.Skipped {
		out.Standing = unreferenced
	} else if f.Unit.Untyped() {
		out.Standing = incomplete
	}
	if !c.roots[p] {
		return out
	}
	sup := f.suppressions
	fileMap := map[string]*ast.File{}
	for _, file := range f.Unit.Files {
		fileMap[c.fset.PositionFor(file.Package, false).Filename] = file
	}
	decls := newDeclFinder(f.Unit, c.fset)
	c.proc.Files, c.proc.Ignore, c.proc.Place = fileMap, sup.covers, decls.at
	if c.o.Held {
		c.proc.Ignore = nil
	}
	issues, unshown, atShadow := c.configs.unitIssues(f.Unit, c.fset, f.Diagnostics, sup, c.again, c.proc.IsGenerated)
	c.state[p].unshown = unshown
	out.Issues, out.Suppressed = c.proc.Filter(issues)
	out.Unshown = atShadow
	for _, is := range c.reasons(f.Unit, sup, out.Issues) {
		is.Place = decls.at(is.Written())
		out.Issues = append(out.Issues, is)
	}
	var suppressed []report.Issue
	out.Foreign, suppressed = sup.reportedForeign(decls)
	out.Suppressed = append(out.Suppressed, suppressed...)
	out.Uses = sup.uses(decls)
	if f.Unit.TestMain.IsValid() {
		out.TestMain = sup.reported(f.Unit.TestMain)
	}
	return out
}

// reasons returns why a package does not compile, or was not analyzed, as far as shown
// does not say it. They go past the filters, which also drop the errors in a generated or
// ignored file, so that no such package passes without a word.
func (c *computation) reasons(u *check.Unit, sup *suppressions, shown []report.Issue) []report.Issue {
	told := slices.ContainsFunc(shown, func(is report.Issue) bool {
		// One that a run leaves out says nothing.
		return (is.Rule == typecheckRule || is.Rule == syntaxRule) && is.ReportedIn == ""
	})
	reasons := missingTypeIssues(u, sup.placer)
	var syntax []report.Issue
	if !told || len(u.ParseErrors) > 0 {
		// cgo's output is no file to report, and a golyze cache inside the
		// module makes packages of it.
		errs := slices.DeleteFunc(compileIssues(u, sup.placer), func(is report.Issue) bool {
			return is.ReportedIn != "" || !report.ShowsIn(is.Pos.Filename) || cgoWrote(u, c.fset, is.Pos.Filename)
		})
		syntax = slices.DeleteFunc(slices.Clone(errs), func(is report.Issue) bool { return is.Rule != syntaxRule })
		// A missing type is a reason of its own beside an error that is shown.
		if !told && len(syntax) > 0 {
			reasons = nil
		} else if !told && len(errs) > 0 {
			reasons = errs
		}
	}
	return c.configs.skippedIssues(u, syntax, reasons, shown, c.proc)
}

// settle runs once per package of a wave, after those of the wave that it imports, one
// at a time.
func (c *computation) settle(p *load.Package, f finished, out outcome) {
	st := c.state[p]
	st.surface, st.outcome = c.cut.settle(p, f.Finished, f.unsettled), out
	if e := st.entry; e != nil && os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
		// bench replay reads this line.
		c.logf("computed again %s: api %s, facts %s, issues %s", p.ID,
			sameOrNew(e.Surface.API == st.surface.API), sameOrNew(e.Facts.Digest == st.facts.Digest), sameOrNew(sameIssues(e.outcome.Issues, out.Issues)))
	}
	if !c.keeps(p, f, out) {
		return
	}
	e := pkgEntry{Deps: depRefs(p, c.state), Surface: st.surface, Facts: st.facts, Headers: p.Built().Headers, Checkout: c.o.checkout.dir, Own: c.o.checkout.dir != "" && namesAbsolute(f.Unit.Files)}
	var read bool
	if e.Bodies, read = c.cut.bodies(f.Asked); !read {
		return
	}
	e.Shown = c.cut.shown(p, f.Unit, slices.Concat(out.Issues, out.Suppressed), out.Unshown)
	// A finding that golyze cannot show is an error at another level.
	if _, outside := c.configs.outside.Load(p); outside || len(out.Unshown) > 0 {
		e.Config = c.configs.wholeKey(p)
	}
	c.write(p, st.key, e, out, c.cut.refsOf(p, f.unsettled))
}

// keeps reports whether what the run found of a package goes into the cache.
func (c *computation) keeps(p *load.Package, f finished, out outcome) bool {
	st := c.state[p]
	// An entry of a package that does not parse, or that imports one, would
	// not hold for other targets, which decide who reports the errors, nor
	// for a run that reads fewer of the function bodies of a dependency.
	unparsed := len(f.Unit.ParseErrors) > 0 || f.Unit.DepErrors
	// No later run has an edited file at the same place. An entry of a
	// package that golyze could not read, or that imports one, would
	// spare the next run the check that fails.
	if c.cannot.err() != nil || c.store == nil || c.placed[p] || !f.Clean || len(st.unshown) > 0 || f.Unit.Types == nil || unparsed || st.key == (cache.Key{}) {
		return false
	}
	// Whether a package outside the lint passes a type error on depends on the
	// targets, except for one in the module cache, which is never a target. An entry
	// does not say that it passes one on.
	if _, fixed := c.cut.frozen.key(p); !c.roots[p] && (st.wrong != "" || !fixed && (len(f.Unit.TypeErrors) > 0 || f.Unit.ImportsTypeError())) {
		return false
	}
	// What cgo needs can appear where no key looks, such as a header
	// that a system package installs.
	if c.g.LacksCgo(p) || p.Built().HeadersUnknown {
		return false
	}
	if c.roots[p] {
		if f.suppressions.elsewhere {
			return false
		}
		for _, is := range out.Issues {
			// Its key has the text of go.mod too, for the rules that read it.
			if !slices.Contains(p.Sources, is.Pos.Filename) && !assemblyOf(p, is.Pos.Filename) && (c.configs.goMods[p] == nil || is.Pos.Filename != filepath.Join(p.Module.Dir, "go.mod")) {
				return false
			}
		}
	}
	return true
}

// write stores an entry beside the run. pending are its references, or nil when it has them.
func (c *computation) write(p *load.Package, key cache.Key, e pkgEntry, out outcome, pending *pendingRefs) {
	last := c.state[p].entry
	if c.state[p].rewrite {
		last = nil // the new one holds for its dependencies too
	}
	c.writes.Go(func() {
		c.writeSem <- struct{}{}
		defer func() { <-c.writeSem }()
		if pending != nil {
			e.Refs = c.cut.fillRefs(pending)
		}
		// Last, since what goes into the entry is read up to here.
		if !c.ft.changedFor(p, c.g, c.goModInKey) {
			e.Own = e.Own || !e.shareable(out)
			key := c.o.checkout.key(key, e.Own)
			if last != nil && last.Own == e.Own && !slices.Equal(last.Deps, e.Deps) {
				_ = c.store.Move(cache.Package, key, replacedKey(key, last.Deps))
			}
			writeEntry(c.store, key, e, out)
		}
	})
}
