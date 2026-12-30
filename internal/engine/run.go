package engine

import (
	"bytes"
	"cmp"
	"encoding/gob"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/stdfacts"
)

// Run lints.
func Run(o Options) (*Result, error) {
	res, err := run(o)
	if err != nil || !o.Fixes || len(o.Edited) > 0 || res.ofFindings() {
		return res, err
	}
	// The cache tells a change by size and modification time. A fix must not
	// go by findings about another text.
	o.readAll = true
	return run(o)
}

// ofFindings reports whether the files that fixes would edit hold the text that the
// findings are about.
func (r *Result) ofFindings() bool {
	ids := map[string]report.TextID{}
	for _, is := range slices.Concat(r.Issues, r.Hidden) {
		fx := is.Fix()
		if fx == nil {
			continue
		}
		for _, e := range fx.Edits {
			if _, ok := ids[e.File]; !ok {
				b, err := os.ReadFile(e.File)
				if err != nil {
					return true // the fix says so
				}
				ids[e.File] = report.IDOf(b)
			}
			if ids[e.File] != e.Of {
				return false
			}
		}
	}
	return true
}

func run(o Options) (*Result, error) {
	t0 := time.Now()
	logf := func(format string, args ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, "golyze: %6.0fms "+format+"\n", append([]any{float64(time.Since(t0).Microseconds()) / 1000}, args...)...)
		}
	}
	if IsWorker {
		logf("this golyze has the Go rules of %s: %s", strings.Join(GoRuleModules, ", "), GoRulesBuild)
	}
	far := startProgress(o, t0)
	defer far.stop()
	ed, err := newEdited(o.TempDir, o.Edited)
	if err != nil {
		return nil, err
	}
	defer ed.close()
	o.read = ed.read
	lookup := ed.lookup(o.lookup())
	if o.Held {
		lookup, o.Sole = lookup.Everywhere(o.Rules[0]), true
	}
	var store *cache.Store
	if o.CacheDir != "" {
		if store, err = cache.Open(o.CacheDir); err != nil {
			logf("cache off: %v", err)
			store = nil
		}
	}
	// Opening the cache can have made its directory in one that the run stamps.
	began := time.Now()
	t, err := resolveTargets(o.Dir, lookup, o.Patterns)
	if err != nil {
		return nil, err
	}
	if t.none() {
		res := &Result{Unlinted: t.nothing()}
		if o.LeaveOutUnbuilt {
			res.LeftOut = slices.Sorted(maps.Keys(ed.files))
		}
		return res, nil
	}
	runKey := runKey(o, t)
	var prev *manifest
	// The manifest names the configuration by its file, which does not hold an
	// unsaved one: a later run with the file would return this run's issues.
	manifests := store != nil && !o.Fresh && !lookup.Unsaved()
	others := newParts(o)
	defer others.stop()
	if manifests && !o.readAll {
		prev = readManifest(store, runKey)
		if prev != nil && prev.SkippedUnread && !o.SkipUnread {
			prev = nil
		}
		// A part has its result in no manifest.
		if prev != nil && ed.none() && !o.Part && !o.Listed && prev.unchanged() && others.same(prev.Golyzes) && (!o.Fixes || prev.readFixes(store)) {
			logf("no change since the last run")
			return prev.result(o, t), nil
		}
	}
	manifests = manifests && ed.none()
	// Before the listing: a modification time does not tell a file that is added
	// there during the run from an entry that golyze stores.
	var cacheDir nameStamp
	if manifests && load.ModuleRoot(o.CacheDir) != "" {
		cacheDir = nameStamp{o.CacheDir, cache.OthersKey(o.CacheDir)}
	}
	PrepareHeap()
	build := guessBuilds(o.Dir, lookup, t, prev)
	lopts := load.Options{Dir: o.Dir, Patterns: t.patterns, Tests: build.tests, Tags: build.tags, AsyncCgo: true, Edited: ed.files, TempDir: ed.root}
	if err := t.refusedSets(lopts); err != nil {
		return nil, err
	}
	if store != nil {
		lopts.CgoDir = cache.Cgo.In(o.CacheDir)
		// After a run of the same configuration, the cgo cache most likely
		// holds the files already (an edit of go-sqlite3's plain Go files
		// paid 6% wall time and 50% CPU time for the early listing).
		lopts.EarlyCgo = prev == nil && ed.none() // it lists the files on disk
	}
	var prevHeaders map[string]listingText
	lostHeaders := false // removed from the cache since that run
	if prev != nil {
		prevHeaders = readHeaders(store, prev.Headers)
		lostHeaders = prevHeaders == nil && prev.Headers != (cache.Key{})
	}
	var g *load.Graph
	var listing cache.Key
	if prev != nil && prev.Listing != (cache.Key{}) {
		// A content-only edit leaves go list's answer as it was, and go
		// list is most of an edit run's time on large modules.
		edited, ok := prev.editedFiles(func() map[string]cache.Key { return readDirNames(store, prev.DirNames) })
		edited = ed.add(edited)
		b, stored := store.Get(cache.Listing, prev.Listing)
		switch {
		case !ok:
			logf("listing: more than Go file contents changed")
		case !stored || lostHeaders:
			logf("listing: not in the cache")
		default:
			rg, err := load.Reload(b, lopts)
			if err != nil {
				logf("listing: %v", err)
				break
			}
			defer rg.StopCgo()
			if sameListing(rg, edited, prevHeaders, ed.files, lopts.Tags) {
				g, listing = rg, prev.Listing
				logf("reused the package listing (%d edited files)", len(edited))
			} else {
				lopts.Known = rg.Known(edited)
				logf("listing: an edit changes imports, names or constraints")
			}
		}
	}
	fset := token.NewFileSet()
	var pre *check.Preparse
	reused := g != nil
	if !reused {
		// The cores are mostly idle while go list runs. Half of them gave
		// the same wall time as all, for less CPU time. After a run, most
		// packages are cached and the parses would be wasted (lo's edit of
		// a file with constraints: 31% more CPU time).
		if ctxt, ok := load.BuildContext(lopts); ok && prev == nil {
			pre = check.StartPreparse(fset, ctxt, max(1, procs(o.Procs)/2), func(fn func(string, []fs.DirEntry)) { load.PatternDirs(lopts, fn) })
		}
	}
	for !reused {
		g, err = load.Load(lopts)
		pre.Stop()
		if err != nil {
			return nil, err
		}
		defer g.StopCgo()
		logf("listed %d packages, %d roots (go list %v cpu, go env %v cpu, own lister %v wall%s)", len(g.Packages), len(g.Roots), g.ListCPU.Round(time.Millisecond), g.EnvCPU.Round(time.Millisecond), g.OwnWall.Round(time.Millisecond), map[bool]string{true: ", own lister declined: " + g.OwnFallback}[g.OwnFallback != ""])
		want, err := build.wanted(lopts, lookup, g)
		if err != nil {
			return nil, err
		}
		done := build.same(want)
		if build = want; done {
			break
		}
		// The packages that are listed tell which configurations apply, so
		// the guess can be wrong, once.
		logf("listing again: the configurations ask for the build tags %q and tests=%v", build.tags, build.tests)
		if err := g.WaitCgo(); err != nil {
			return nil, err
		}
		lopts.Tags, lopts.Tests, lopts.Known = build.tags, build.tests, nil
	}
	// Also after Reload, whose graph is that of the go.mod files.
	g.RaiseGo(o.RaiseGo)
	if err := moduleNeedsNewer(g); err != nil {
		return nil, err
	}
	if lopts.Tests {
		g.DropTests(func(dir string) bool {
			c, err := lookup.In(dir)
			return err == nil && c.IgnoresTestsIn(dir)
		})
	}
	if err := t.unmatched(lopts, g, lookup, o.Named); err != nil {
		return nil, err
	}
	skippedUnread, err := unreadTargets(o, g, lopts.Tags)
	if err != nil {
		return nil, err
	}
	builds := &buildOf{o.Dir, lookup, func() map[string]string { return g.GoEnv }, lopts.Tags}
	skippedTarget, err := t.unimportable(o, builds, lopts, g)
	if err != nil {
		return nil, err
	}
	skippedUnread = skippedUnread || skippedTarget
	if err := t.narrow(lopts, g); err != nil {
		return nil, err
	}
	linted := checked(g.Roots)
	// The walk goes beside the checks, not after them. A comparison runs on
	// wider patterns than the run was given. A run without a change takes the
	// answer of the run before, which stamped every directory and go.mod that this reads.
	var notLinted chan report.NotLinted
	if !o.Part && !o.Compare {
		notLinted = make(chan report.NotLinted, 1)
		mains := slices.Sorted(maps.Keys(rootModuleDirs(g.Roots)))
		go func() { notLinted <- t.unlintedDirs(builds, o.Patterns, mains) }()
	}
	placed, leftOutEdits, err := ed.place(g, o.LeaveOutUnbuilt)
	if err != nil {
		return nil, err
	}
	full, err := newScope(o, lookup, g.Roots)
	if err != nil {
		return nil, err
	}
	// Such a package says nothing of its errors, so those that import it do.
	g.Unreport(func(p *load.Package, file string) bool {
		c, err := lookup.In(p.Dir)
		return err == nil && c.Ignored(file)
	})
	compared := moduleConfigs(lookup, g)
	if err := full.compare(compared, g); err != nil {
		return nil, err
	}
	if n := len(full.configs); n > 1 {
		logf("%d configurations apply", n)
	}
	readBaselines := startBaselines(o, g)
	files := sync.OnceValue(func() *writable { return newWritable(g, ed) })
	var notNeeded []report.NotNeeded
	if !o.Part {
		// Of all roots together: what one of them needs is not to be removed.
		notNeeded = full.retire(g.Roots)()
	}
	ft := newFiles(prev)
	if lostHeaders {
		ft = newFiles(nil) // reads every file again, for its header
	}
	ft.prevHeaders = prevHeaders
	ft.sources, ft.start, ft.edited = g.Sources, began, ed
	inputs := sync.OnceValue(func() *listingInputs { return newListingInputs(g, lopts) })
	if manifests && !o.Part && len(full.elsewhere) > 0 {
		// Before another golyze reads them: stamped at the end, a file edited
		// during the run would go with the findings of its text before.
		sources, rest := dependedOn(inputs(), full)
		ft.hashAll(sources)
		ft.hashAll(rest)
	}
	own, err := others.divide(full, g.Roots)
	if err != nil {
		return nil, err
	}
	configs, elsewhere := own.scope, own.others
	if prev == nil || prev.Fixes != (cache.Key{}) {
		// It takes milliseconds, for which the end of an edit run would wait.
		go files()
	}
	if len(elsewhere) > 0 {
		logf("%d other golyzes lint the packages that need their Go rules; %d packages are left", len(elsewhere), len(own.roots))
	} else if o.Part {
		logf("this golyze lints the %d packages that need the Go rules of %s", len(own.roots), strings.Join(GoRuleModules, ", "))
	}
	if configs != full || o.Part {
		configs.retire(own.roots)
	}
	if o.Sole && (o.Held || !configs.mostlyCached(o, store, g, own.roots, ft, lopts.Tags)) {
		logf("only %s runs", strings.Join(o.Rules, ", "))
		configs.keep(o.Rules)
	}
	checks := configs.checks
	analyzers := make([]*analysis.Analyzer, 0, len(checks))
	for _, c := range checks {
		analyzers = append(analyzers, c.Analyzer)
	}
	// At the end of the run the walk (30 to 60ms on large modules) delayed
	// the exit. Stamped before the analysis, a file added during the run,
	// which the listing lacks, also makes the next run list again.
	dirStamps, leftOut := make(chan stampedDirs, 1), make(chan error, 1)
	go func() {
		var dirs stampedDirs
		if manifests {
			dirs = inputs().stampDirs(full.configs, cacheDir)
			ft.hashAll(slices.Concat(dirs.leftOut, dirs.invalid, dirs.modules))
			dirStamps <- dirs
		}
		if !ed.none() && !o.LeaveOutUnbuilt {
			leftOut <- nil // --fix: the run on the files as they are has checked it
			return
		}
		leftOut <- full.checkLeftOut(lopts, dirs.configs, manifests)
	}()

	factAnalyzers := driver.FactAnalyzers(analyzers)
	stdTypes, err := stdTypesOf(g, lopts.Tags)
	if err != nil {
		return nil, err
	}
	logf("standard library types: %v", stdTypes != nil)
	sizes := types.SizesFor("gc", goarchOf(g))
	var bundle *stdfacts.Bundle
	// The bundle has no facts of a repository's Go rule, whose name can be
	// that of an analyzer it has. They are computed next to those it has.
	var known []*analysis.Analyzer
	unknown := false
	// unshipped: an analyzer that golyze knows has no facts in the bundle, so
	// the standard library is computed for it as for an unknown one.
	unshipped := false
	// bundled reports whether the bundle has the facts of a. A published
	// analyzer that golyze knows by its fact type is not in it, and dropping the
	// bundle for one would run every built-in facts analyzer on the standard
	// library too.
	bundled := func(a *analysis.Analyzer) bool {
		if len(a.FactTypes) == 0 {
			return true
		}
		if bundle == nil || !driver.KnownFacts(a) {
			return false
		}
		_, ok := bundle.Flags[a.Name]
		return ok
	}
	for _, a := range factAnalyzers {
		if !driver.KnownFacts(a) {
			unknown = true
		} else if len(a.FactTypes) > 0 {
			known = append(known, a)
		}
	}
	if len(known) > 0 && os.Getenv("GOLYZE_STDFACTS") != "off" {
		// The bundle holds the facts of every analyzer golyze has, so gob
		// must know all their types, not only those of this run.
		var every []*analysis.Analyzer
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				every = append(every, c.Analyzer)
			}
		}
		driver.RegisterFacts(every)
		key := stdfacts.Key(g.Toolchain, g.GoEnv, lopts.Tags)
		if bundle, err = stdfacts.Load(key, driver.FactAnalyzers(known)); err != nil {
			return nil, err
		}
		if bundle != nil && !slices.ContainsFunc(known, bundled) {
			bundle = nil
		} else if bundle != nil && slices.ContainsFunc(known, func(a *analysis.Analyzer) bool { return !bundled(a) }) {
			unshipped = true
		}
		logf("standard library facts %q: %v", key, bundle != nil)
	}
	roots := map[*load.Package]bool{}
	for _, r := range own.roots {
		roots[r] = true
	}
	shippedFacts := func(p *load.Package) ([]byte, bool) {
		// With these facts a package is done without being looked at, so one
		// to lint must not have them.
		if bundle == nil || !p.Standard || roots[p] || p.ForTest != "" || p.RunsCgo {
			return nil, false
		}
		facts, ok := bundle.Packages[p.PkgPath]
		return facts, ok
	}

	// Decide which packages need computing. A package is computed when it
	// has no entry; one with an entry waits for its dependencies, and its
	// entry is used if they kept their API and facts.
	factsKey, rootKey := configs.keys(o)
	buildKey := buildKey(g, lopts.Tags)
	order := needed(own.roots)
	again := newReruns(configs, own.roots)
	reruns, rerunRequired := again.driver()
	if len(reruns) > 0 {
		logf("options differ between files: checks run with up to %d sets of options", len(reruns)+1)
	}
	state := make(map[*load.Package]*pkgState, len(order))
	goModInKey := readsGoMod(checks)
	var lookups sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, lookupLimit)
	for _, p := range order {
		st := &pkgState{}
		state[p] = st
		_, shipped := shippedFacts(p)
		if shipped && !unknown && !unshipped {
			// The bundle is fixed per toolchain, so its key stands for
			// both the API and the facts.
			st.decided, st.bundled = true, true
			st.surface.API = cache.NewHasher("stdapi").String(bundle.Key).String(p.ID).Sum()
			st.facts.Digest = st.surface.API
			st.outcome.Standing = presumed
			continue
		}
		cfgKey := factsKey
		if roots[p] {
			cfgKey = rootKey(p)
		}
		lookups.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			src, ok := sourceHash(p, g, ft, goModInKey)
			k := pkgKey(p, cfgKey, buildKey, src, roots[p], shipped)
			var e *cachedPackage
			if ok {
				e = readEntry(store, k)
			}
			if e != nil && !load.SameHeaders(e.Headers) || e != nil && e.Config != (cache.Key{}) && e.Config != configs.wholeKey(p) {
				e = nil
			}
			// It does not have the errors, which say what a fix broke.
			if e != nil && e.outcome.Standing == incomplete && roots[p] && !ed.none() {
				e = nil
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
	pkgConfig, answered := g.PkgConfigs()
	if !answered {
		// Entries can hold for all that import a package for which pkg-config
		// fails, and no wave would wait for the error.
		if err := g.WaitCgo(); err != nil {
			return nil, err
		}
	}
	logf("looked up %d packages", len(order))
	skipUnreferenced(g, own.roots, order, state)

	res := &Result{Kept: Kept{NotNeeded: notNeeded}, LeftOut: leftOutEdits}
	var timer *driver.Timer
	if o.Timing {
		res.Times = &Times{timed: map[string]bool{}, all: map[string]bool{}}
		for _, p := range g.Roots {
			res.Times.all[timePackage(p)] = true
		}
		res.Times.checks, timer = checks, &res.Times.timer
	} else if far != nil {
		res.Times = &Times{checks: checks}
		res.Times.timer.From = t0.Add(LongAfter / 2)
	}
	if res.Times != nil {
		res.Times.loaded = time.Since(t0)
		defer func() { res.Times.took = time.Since(t0) }()
	}
	var all []report.Issue
	var cannot unreadable
	var writes sync.WaitGroup
	// Deferred, because a run that fails must not write to the cache after it
	// returned either.
	defer writes.Wait()
	// A thousand writes at once into the cache's few directories took
	// longer than the same writes a few at a time (APFS serializes changes
	// to a directory).
	writeSem := make(chan struct{}, 8)
	proc := &report.Processor{Generated: report.GeneratedStrict, Fset: fset, ReadFile: o.read}
	if o.Held {
		proc.Generated = report.GeneratedOff
	}
	cut := newRefCutoff(order, state, g.ModCache(), slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.FindsByName }), goRuleHeld(checks), goRuleFollows(checks), &declarations{fset: fset, read: func(name string) ([]byte, error) {
		b, err := o.read(name)
		ft.verifyHashed(name)
		return b, err
	}}, logf)
	if cut.wide {
		logf("Go rules may look up what the source does not refer to, so every API change of a dependency and every edit of go.mod checks a package again: %s", heldReasons())
	}
	alone, reasons := statefulGroups(checks)
	for _, why := range reasons {
		logf("%s", why)
	}
	if store != nil {
		// Entries are written while facts are encoded, and gob numbers a type
		// when it first encodes it. Numbered here, theirs cannot shift those of
		// the types a fact's own GobEncode uses (inline's), whose bytes are digested.
		_ = gob.NewEncoder(io.Discard).Encode(entryRest{})
		_ = gob.NewEncoder(io.Discard).Encode([]storedFix{})
	}
	waves := 0
	importers := newImportersOfUnparsed(order, own.roots, state)
	for {
		misses := importers.compute()
		for _, p := range order {
			st := state[p]
			if st.decided || st.miss {
				continue
			}
			ready := true
			for _, d := range st.depList(p) {
				if !state[d].decided {
					ready = false
				}
			}
			switch {
			case ready && (valid(st.entry, depRefs(p, state)) || cut.validThroughRefs(p)) && cut.stillShown(st.entry):
				st.decided = true
				st.surface, st.facts, st.outcome = st.entry.Surface, st.entry.Facts, st.entry.outcome
				configs.relevel(st.outcome.Issues, p)
				if st.rewrite && store != nil {
					e, o, key := st.entry.pkgEntry, st.outcome, st.key
					e.Deps, e.Refs = depRefs(p, state), st.refs
					writes.Go(func() {
						writeSem <- struct{}{}
						if !ft.changedFor(p, g, goModInKey) {
							writeEntry(store, key, e, o)
						}
						<-writeSem
					})
				}
			case ready || st.entry == nil:
				if os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
					why := "no entry"
					if st.entry != nil {
						why = "deps changed:"
						now := depRefs(p, state)
						if len(now) != len(st.entry.Deps) {
							why += " list"
						} else {
							for i := range now {
								if now[i].API != st.entry.Deps[i].API {
									why += " api:" + now[i].ID
								}
								if now[i].FactsDigest != st.entry.Deps[i].FactsDigest {
									why += " facts:" + now[i].ID
								}
							}
						}
					}
					logf("miss %s: %s", p.ID, why)
				}
				st.miss = true
				misses = append(misses, p)
			}
		}
		if len(misses) == 0 {
			break
		}
		if cut.wide {
			misses = append(misses, cut.importersOf(misses, order)...)
		}
		// A waiting package that a computed one imports is computed with
		// it: its types and facts are needed now.
		inWave := map[*load.Package]bool{}
		for _, p := range misses {
			inWave[p] = true
		}
		for _, p := range slices.Backward(order) {
			if !inWave[p] {
				continue
			}
			for _, d := range state[p].depList(p) {
				if st := state[d]; !st.decided && !inWave[d] {
					st.miss = true
					inWave[d] = true
					misses = append(misses, d)
				}
			}
		}
		waves++
		if far != nil {
			decided := 0
			for _, p := range order {
				if state[p].decided {
					decided++
				}
			}
			far.set(decided, len(order))
			// To find out who needs what costs a run on a few packages more than it tells.
			if !o.Timing && len(misses) >= timedFrom {
				timer = &res.Times.timer
			}
		}
		var wroots, compute, maybe []*load.Package
		for _, p := range misses {
			if roots[p] {
				wroots = append(wroots, p)
			}
		}
		// A computed package that a root of the wave imports may turn out
		// to be referred to only by bodies, which the driver then skips;
		// one that a package of a later wave waits for is computed.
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
		for _, r := range wroots {
			walk(r)
		}
		for _, p := range order {
			if st := state[p]; !st.decided && !inWave[p] {
				for _, d := range st.depList(p) {
					later[d] = true
				}
			}
		}
		for _, p := range misses {
			switch {
			case roots[p]:
			case reach[p] && !later[p]:
				maybe = append(maybe, p)
			default:
				compute = append(compute, p)
			}
		}
		w := newWave(misses)
		w.finish = func(p *load.Package, f driver.Finished) finished {
			cannot.add(f.Unit, g.Toolchain, fset)
			if !f.Skipped {
				ft.verify(hashedFiles(p, g, goModInKey), f.Unit.Texts)
			}
			st := state[p]
			st.pruned, st.deps = f.Pruned, f.Kept
			st.unparsed = !f.Skipped && (f.Unit.Types == nil || len(f.Unit.ParseErrors) > 0)
			st.facts = factSet{f.Facts, f.FactsDigest}
			if placed[p] {
				st.errors = append(ed.typeErrors(fset, f.Unit.TypeErrors), ed.newer(fset, f.Unit)...)
			} else if roots[p] && !ed.none() {
				st.errors = ed.typeErrors(fset, f.Unit.TypeErrors)
			}
			own := finished{Finished: f, unsettled: cut.finish(p, f)}
			if roots[p] {
				own.suppressions = configs.readSuppressions(o, f.Unit, fset)
			}
			return own
		}
		w.report = func(p *load.Package, f finished) outcome {
			out := outcome{Standing: analyzed}
			if f.Skipped {
				out.Standing = unreferenced
			} else if f.Unit.Untyped() {
				out.Standing = incomplete
			}
			if !roots[p] {
				return out
			}
			sup := f.suppressions
			fileMap := map[string]*ast.File{}
			for _, file := range f.Unit.Files {
				fileMap[fset.PositionFor(file.Package, false).Filename] = file
			}
			decls := newDeclFinder(f.Unit, fset)
			proc.Files, proc.Ignore, proc.Place = fileMap, sup.covers, decls.at
			if o.Held {
				proc.Ignore = nil
			}
			issues, unshown, atShadow := configs.unitIssues(f.Unit, fset, f.Diagnostics, sup, again, proc.IsGenerated)
			state[p].unshown = unshown
			out.Issues, out.Unshown = proc.Filter(issues), atShadow
			// Past the filters, so that no package that does not compile, or is
			// skipped, passes without a word. They also drop the errors in a
			// generated or ignored file.
			told := slices.ContainsFunc(out.Issues, func(is report.Issue) bool {
				// One that a run leaves out says nothing.
				return (is.Rule == typecheckRule || is.Rule == syntaxRule) && is.ReportedIn == ""
			})
			reasons := missingTypeIssues(f.Unit, sup.placer)
			var syntax []report.Issue
			if !told || len(f.Unit.ParseErrors) > 0 {
				// cgo's output is no file to report, and a golyze cache inside the
				// module makes packages of it.
				errs := slices.DeleteFunc(compileIssues(f.Unit, sup.placer), func(is report.Issue) bool {
					return is.ReportedIn != "" || !report.ShowsIn(is.Pos.Filename) || cgoWrote(f.Unit, fset, is.Pos.Filename)
				})
				syntax = slices.DeleteFunc(slices.Clone(errs), func(is report.Issue) bool { return is.Rule != syntaxRule })
				// A missing type is a reason of its own beside an error that is shown.
				if !told && len(syntax) > 0 {
					reasons = nil
				} else if !told && len(errs) > 0 {
					reasons = errs
				}
			}
			for _, is := range configs.skippedIssues(f.Unit, syntax, reasons, out.Issues, proc) {
				is.Place = decls.at(is.Written())
				out.Issues = append(out.Issues, is)
			}
			out.Foreign = sup.reportedForeign(decls)
			out.Uses = sup.uses(decls)
			if f.Unit.TestMain.IsValid() {
				out.TestMain = sup.reported(f.Unit.TestMain)
			}
			return out
		}
		w.settle = func(p *load.Package, f finished, out outcome) {
			st := state[p]
			st.surface, st.outcome = cut.settle(p, f.Finished, f.unsettled), out
			if e := st.entry; e != nil && os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
				// bench replay reads this line.
				logf("computed again %s: api %s, facts %s, issues %s", p.ID,
					sameOrNew(e.Surface.API == st.surface.API), sameOrNew(e.Facts.Digest == st.facts.Digest), sameOrNew(sameIssues(e.outcome.Issues, out.Issues)))
			}
			// An entry of a package that does not parse, or that imports one, would
			// not hold for other targets, which decide who reports the errors, nor
			// for a run that reads fewer of the function bodies of a dependency.
			unparsed := len(f.Unit.ParseErrors) > 0 || f.Unit.DepErrors
			// No later run has an edited file at the same place. An entry of a
			// package that golyze could not read, or that imports one, would
			// spare the next run the check that fails.
			if cannot.err() != nil || store == nil || placed[p] || !f.Clean || len(st.unshown) > 0 || f.Unit.Types == nil || unparsed || st.key == (cache.Key{}) {
				return
			}
			// What cgo needs can appear where no key looks, such as a header
			// that a system package installs.
			if g.LacksCgo(p) || p.Built().HeadersUnknown {
				return
			}
			if roots[p] {
				if f.suppressions.elsewhere {
					return
				}
				for _, is := range out.Issues {
					// Its key has the text of go.mod too, for the rules that read it.
					if !slices.Contains(p.Sources, is.Pos.Filename) && !assemblyOf(p, is.Pos.Filename) && (configs.goMods[p] == nil || is.Pos.Filename != filepath.Join(p.Module.Dir, "go.mod")) {
						return
					}
				}
			}
			e := pkgEntry{Deps: depRefs(p, state), Surface: st.surface, Facts: st.facts, Headers: p.Built().Headers}
			e.Shown = cut.shown(p, f.Unit, out.Issues, out.Unshown)
			// A finding that golyze cannot show is an error at another level.
			if _, outside := configs.outside.Load(p); outside || len(out.Unshown) > 0 {
				e.Config = configs.wholeKey(p)
			}
			pr := cut.refsOf(p, f.unsettled)
			key := st.key
			writes.Go(func() {
				writeSem <- struct{}{}
				if pr != nil {
					e.Refs = cut.fillRefs(pr)
				}
				// Last, since what goes into the entry is read up to here.
				if !ft.changedFor(p, g, goModInKey) {
					writeEntry(store, key, e, out)
				}
				<-writeSem
			})
		}
		dr := driver.Run(g, driver.Options{
			Fset: fset, Preparse: pre, ReadFile: o.read, Sizes: sizes, Procs: o.Procs, Analyzers: analyzers, Select: configs.selection(), Timer: timer, Labels: o.Labels,
			Slow: slowWarning(o.Warn, checks), SlowAfter: SlowAfter,
			Roots: wroots, Compute: compute, Maybe: maybe, Finished: func(f driver.Finished) {
				w.done(f)
				if w.in[f.Unit.Pkg] {
					far.one()
				}
			},
			Parsed: func(p *load.Package) {
				// finish verifies the others, whose analyzers can read them later.
				if !w.in[p] {
					ft.verify(hashedFiles(p, g, false), nil)
				}
			},
			Reruns: reruns, RerunRequired: rerunRequired, Alone: alone,
			// A Go rule that looks a name up must not find a package empty.
			Prune:  !cut.far(),
			Refers: cut.records,
			// The processor drops every diagnostic in these files.
			Skip: ast.IsGenerated, Local: linters.Local(), Views: linters.Views(),
			// Export data leaves out what importers cannot reach, and a rule that
			// looks past the references would miss it.
			StdTypes: func(p *load.Package) []byte {
				if stdTypes == nil || p.ForTest != "" || p.RunsCgo || unknown && cut.far() {
					return nil
				}
				return stdTypes.Package(p.PkgPath)
			},
			StdFacts: shippedFacts, Shipped: bundled,
			Facts: func(p *load.Package) ([]byte, bool) {
				if st := state[p]; st != nil && st.decided && st.outcome.Standing != unreferenced {
					return st.facts.Encoded, true
				}
				return nil, false
			},
		})
		if err := g.WaitCgo(); err != nil {
			return nil, err
		}
		if len(reruns) > 0 {
			again.restore()
			if again.err != nil {
				return nil, &ConfigError{again.err}
			}
		}
		if err := cannot.err(); err != nil {
			return nil, err
		}
		skipped := 0
		for _, p := range misses {
			if state[p].outcome.Standing == unreferenced {
				skipped++
			}
		}
		logf("wave %d: computed %d packages (%d linted, %d skipped), checks done at %dms", waves, len(misses)-skipped, len(wroots), skipped, dr.CheckDone.Milliseconds())
		if o.Timing {
			for _, p := range wroots {
				res.Times.timed[timePackage(p)] = true
			}
			if o.Log != nil {
				logSpent(o.Log, dr)
			}
		}
		res.Errors = append(res.Errors, dr.Errors...)
		for _, a := range dr.Failed {
			for _, c := range rulesOf(configs.checks, a) {
				res.Failed = append(res.Failed, c.ID())
			}
		}
		for _, p := range misses {
			state[p].decided = true
			res.Errors = append(res.Errors, state[p].unshown...)
		}
		// The variants of a package report the same.
		res.Errors = distinctErrors(res.Errors)
		importers.after(misses)
	}
	if err := <-leftOut; err != nil {
		return nil, err
	}
	d, err := configs.decideAll(order, own.roots, state)
	if err != nil {
		return nil, err
	}
	manifests = manifests && !full.aside.unread
	// whole has what the packages report, also when only files are reported.
	var whole []report.Issue
	var uses, wholeUses []ruleUse
	var foreign, wholeForeign []foreignComment
	add := func(p *load.Package, found outcome) {
		here := t.report(p, found)
		all, uses, foreign = append(all, here.Issues...), append(uses, here.Uses...), append(foreign, here.Foreign...)
		whole, wholeUses, wholeForeign = append(whole, found.Issues...), append(wholeUses, found.Uses...), append(wholeForeign, found.Foreign...)
		if o.Compare {
			res.Unshown = append(res.Unshown, found.Unshown...)
		}
	}
	if o.Listed {
		res.Listed, res.TypeErrors = packagesOf(g, roots, d)
	}
	res.Errors = foldPanics(res.Errors, configs.checks)
	untyped := ed.originals(untypedFiles(own.roots, d))
	cgoFailed := g.CgoFailed()
	if o.Part {
		res.Part = partOf(ed, own.roots, d, untyped, res)
		res.Part.CgoFailed = cgoFailed
		if o.Fresh || o.Fewer {
			res.Part.Seen = newSeen(configs, own.roots, g.ModCache(), d)
		}
	} else {
		for _, p := range order {
			if roots[p] {
				add(p, ed.report(d.outcomes[p]))
			}
		}
	}
	far.set(len(order), len(order))
	var saw []*seen
	if len(elsewhere) > 0 {
		found, err := collect(elsewhere, add)
		if err != nil {
			return nil, err
		}
		logf("the other golyzes linted %d packages", found.packages)
		if o.Timing {
			res.Times.others = found.times
		}
		res.addPackages(found.listed, found.typeErrors)
		cgoFailed = cgoFailed || found.cgoFailed
		untyped = append(untyped, found.untyped...)
		slices.Sort(untyped)
		res.Errors = distinctErrors(append(res.Errors, found.errors...))
		res.Failed = append(res.Failed, found.failed...)
		res.Golyzes, saw = golyzesOf(elsewhere), found.seen
	}
	sortErrors(res.Errors)
	slices.Sort(res.Failed)
	res.Failed = slices.Compact(res.Failed)
	all = append(all, foreignSuppressions(lookup, foreign, all, res.Failed)...)
	whole = append(whole, foreignSuppressions(lookup, wholeForeign, whole, res.Failed)...)
	if !o.Part {
		wholly := slices.DeleteFunc(slices.Clone(g.Roots), func(p *load.Package) bool { return t.partial[p] })
		all = append(all, goModComments(full, wholly, o.read)...)
		whole = append(whole, goModComments(full, g.Roots, o.read)...)
	}
	// After an error some analyzers may not have run.
	if len(res.Errors) == 0 && !o.Part {
		all = append(all, unusedSuppressions(lookup, uses, o.read)...)
		whole = append(whole, unusedSuppressions(lookup, wholeUses, nil)...)
	}
	keepWritable(files, all)
	keepCovering(o.read, commentedFiles(wholeUses, whole), all)
	keepImportedOnce(o.read, all)
	keepLiterals(g, o.read, all)
	records, err := readBaselines()
	if err != nil {
		return nil, err
	}
	res.ModuleConfigs = compared
	// Only a comparison reports less than it lints.
	if o.Within == nil && !o.KeepAtImports {
		elsewhere := func(is report.Issue) bool { return is.ReportedIn != "" }
		all, whole = slices.DeleteFunc(all, elsewhere), slices.DeleteFunc(whole, elsewhere)
	}
	// A comparison matches all findings, and narrows them itself.
	var only []string
	if !o.Compare || o.Sole {
		only = o.Rules
	}
	var hidden []report.Issue
	var renamed []baseline.Renamed
	if o.Baseline {
		all, hidden, renamed = records.hide(report.OnlyRules(all, only), whole, o.absent)
	} else {
		all = report.OnlyRules(all, only)
	}
	res.InBaseline = len(report.Distinct(hidden))
	if o.Listed {
		res.Hidden = hidden
	}
	see := func() *sight {
		all := newSeen(configs, own.roots, g.ModCache(), d)
		for _, s := range saw {
			all.add(s)
		}
		all.spread(g.Roots)
		return newSight(lookup, all, wholeUses)
	}
	if o.Fresh && !o.Part {
		res.sight = see()
	}
	if o.Fewer && !o.Part && len(res.Errors) == 0 {
		res.OfBaseline.Fewer = records.fewer(whole, see, o.absent)
	}
	res.Tags, res.GoBuild, res.Toolchain = lopts.Tags, goBuild(g, lopts.Tags), g.Toolchain
	res.ModuleDirs = slices.Sorted(maps.Keys(mainModuleDirs(g)))
	res.Checked, res.Unanalyzed = linted, t.unanalyzed(lookup, untyped)
	res.Untyped, res.Configs = untyped, full.paths()
	if o.KeepAtImports && !o.Part {
		res.ImportsUntyped = ed.originals(importsUntyped(g.Roots, untyped))
	}
	if o.Rules != nil && !o.Part {
		if res.RuleLevels, err = ruleLevels(o, t, full, g.Roots, lopts.Tags); err != nil {
			return nil, err
		}
	}
	if notLinted != nil {
		res.NotLinted = <-notLinted
	}
	if linted == 0 {
		res.Unlinted = t.nothing()
	}
	res.Packages = modulePackages(g)
	if o.Compare || len(res.OfBaseline.Fewer) > 0 {
		for _, p := range g.Packages {
			if p.Target {
				res.Excluded = append(res.Excluded, p.Ignored...)
			}
		}
		// The variants of a package for its tests have the files too.
		slices.Sort(res.Excluded)
		res.Excluded = slices.Compact(res.Excluded)
	}
	if res.OfBaseline.Beside, err = res.buildsBeside(o); err != nil {
		return nil, err
	}
	if o.Compare {
		sources, others := dependedOn(inputs(), full)
		res.Issues, res.Files = report.Distinct(all), append(sources, others...)
		res.Suppressions = suppressionsOf(uses)
		res.Unshown = distinctUnshown(res.Unshown)
		if o.Sole { // whether the others ran is up to the cache
			res.Suppressions = slices.DeleteFunc(res.Suppressions, func(s Suppression) bool { return !slices.Contains(o.Rules, s.Rule) })
			res.Unshown = slices.DeleteFunc(res.Unshown, func(u Unshown) bool { return !slices.Contains(o.Rules, u.Rule) })
		}
		for _, p := range g.Packages {
			if p.Target && p.Dir != "" {
				res.Linted = append(res.Linted, p.Dir)
			}
		}
		if o.Held {
			without, err := excludedAlone(o.Dir, g.GoEnv["GOMODCACHE"], lopts, res.Packages)
			if err != nil {
				return nil, err
			}
			res.Excluded = append(res.Excluded, without...)
			slices.Sort(res.Excluded)
			res.Excluded = slices.Compact(res.Excluded)
		}
		res.Files = ed.originals(res.Files)
		headers, _ := cHeaders(g)
		res.Headers = userHeaders(headers)
	} else {
		if len(res.Errors) == 0 {
			all = append(all, unexplained(all, res.Unanalyzed)...)
		}
		res.Issues = report.Finish(all)
		res.OfBaseline.Renamed = records.at(renamed, res.Issues)
		for i := range res.Issues {
			// A run with no change need not decode it.
			res.Issues[i].Place = report.Place{}
		}
	}
	res.Safe = countSafe(res.Issues)
	logf("reported %d issues after %d waves", len(res.Issues), waves)
	logf("%s", memory.State())
	if manifests {
		m := &manifest{Written: time.Now().UnixNano(), Kept: res.Kept, Tests: lopts.Tests, CgoFailed: cgoFailed || !answered, PkgConfig: pkgConfig, SkippedUnread: skippedUnread}
		for _, e := range res.Errors {
			m.Errors = append(m.Errors, e.Error())
		}
		headers, known := cHeaders(g)
		m.CHeaders, m.CgoFailed = headers, m.CgoFailed || !known
		dirs := <-dirStamps
		m.record(inputs(), ft, full, dirs)
		if name := cmp.Or(ft.changedFile(), m.changedSince(began, full.configs)); name != "" {
			// The stamps have what the file holds now, and the result can be of
			// what it held before. The manifest of the run before is still right.
			logf("not kept for the next run: %s changed during this one", name)
			return res, nil
		}
		records.stamp(m)
		if o.Absent != nil {
			m.stampRecordFiles(o.Absent.Read())
		}
		m.Listing = listing
		writes.Go(func() {
			if m.Listing == (cache.Key{}) {
				if b, err := g.Listing(lopts.Tests); err == nil {
					k := cache.NewHasher("listing").Bytes(b).Sum()
					if store.Put(cache.Listing, k, b) == nil {
						m.Listing = k
					}
				}
			}
			m.keepFixes(store)
			if len(m.headers) > 0 {
				var buf bytes.Buffer
				if gob.NewEncoder(&buf).Encode(m.headers) == nil {
					k := cache.NewHasher("headers").Bytes(buf.Bytes()).Sum()
					if store.Put(cache.Headers, k, buf.Bytes()) == nil {
						m.Headers = k
					}
				}
			}
			if len(m.dirNames) > 0 {
				var buf bytes.Buffer
				if gob.NewEncoder(&buf).Encode(m.dirNames) == nil {
					k := cache.NewHasher("dirnames").Bytes(buf.Bytes()).Sum()
					if store.Put(cache.DirNames, k, buf.Bytes()) == nil {
						m.DirNames = k
					}
				}
			}
			var buf bytes.Buffer
			if gob.NewEncoder(&buf).Encode(m) == nil {
				_ = store.Put(cache.Run, runKey, buf.Bytes())
			}
		})
	}
	return res, nil
}

// untypedFiles lists the files that only incomplete roots hold: a package and
// its test variants share files.
func untypedFiles(roots []*load.Package, d *decided) []string {
	typed := map[string]bool{}
	var untyped []*load.Package
	for _, p := range roots {
		if d.outcomes[p].Standing == incomplete {
			untyped = append(untyped, p)
		}
	}
	if len(untyped) == 0 {
		return nil
	}
	for _, p := range roots {
		if d.outcomes[p].Standing != incomplete {
			for _, f := range p.Sources {
				typed[f] = true
			}
		}
	}
	var files []string
	for _, p := range untyped {
		for _, f := range p.Sources {
			if !typed[f] {
				files = append(files, f)
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// importsUntyped lists the files of the roots that import, directly or
// indirectly, a package with a file in untyped.
func importsUntyped(roots []*load.Package, untyped []string) []string {
	if len(untyped) == 0 {
		return nil
	}
	broken := map[string]bool{}
	for _, f := range untyped {
		broken[f] = true
	}
	known := map[*load.Package]bool{}
	var reaches func(p *load.Package) bool
	reaches = func(p *load.Package) bool {
		out, ok := known[p]
		if !ok {
			out = slices.ContainsFunc(deps(p), func(d *load.Package) bool {
				return slices.ContainsFunc(d.Sources, func(f string) bool { return broken[f] }) || reaches(d)
			})
			known[p] = out
		}
		return out
	}
	var files []string
	for _, p := range roots {
		if reaches(p) {
			files = append(files, p.Sources...)
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

type sourceLine struct {
	file string
	line int
}

func lineOf(pos token.Position) sourceLine { return sourceLine{pos.Filename, pos.Line} }

func logSpent(w io.Writer, dr *driver.Result) {
	for _, kind := range []string{"root", "dep", "std"} {
		fmt.Fprintf(w, "golyze:   %-5s parse %7.1fms  check %7.1fms  analyze %7.1fms\n", kind,
			ms(dr.Spent[[2]string{kind, "parse"}]), ms(dr.Spent[[2]string{kind, "check"}]), ms(dr.Spent[[2]string{kind, "analyze"}]))
	}
}

// analyzedFiles are the files of p that findings can be in, but for go.mod and
// those that the build leaves out.
func analyzedFiles(p *load.Package) []string {
	return slices.Concat(p.Sources, slices.DeleteFunc(slices.Clone(p.OtherFiles), func(f string) bool { return !report.IsAssembly(f) }))
}

// assemblyOf reports whether name is an assembly file of p, built or not. The
// key of p has its text.
func assemblyOf(p *load.Package, name string) bool {
	return report.IsAssembly(name) && (slices.Contains(p.OtherFiles, name) || slices.Contains(p.Ignored, name))
}

// lintedFiles gives the files of the roots that their .golyze.yaml does not
// ignore. A file is true when analyzers ran on every package of it, which they
// do not on one that does not compile or imports one that does not.
func lintedFiles(configs *scope, roots []*load.Package, d *decided) map[string]bool {
	out := map[string]bool{}
	for _, p := range roots {
		complete := d.outcomes[p].Standing == analyzed
		for _, name := range analyzedFiles(p) {
			if before, ok := out[name]; ok {
				out[name] = before && complete
			} else if !configs.files[p].Ignored(name) {
				out[name] = complete
			}
		}
	}
	return out
}

func goarchOf(g *load.Graph) string {
	if a := g.GoEnv["GOARCH"]; a != "" {
		return a
	}
	return goarch()
}

// userHeaders returns the paths of the headers that are not the toolchain's.
func userHeaders(headers []load.Header) []string {
	var out []string
	for _, h := range headers {
		if !load.OfToolchain(filepath.Clean(h.Path)) {
			out = append(out, h.Path)
		}
	}
	return out
}

// cHeaders returns the headers of the packages that use cgo, and whether they
// are all known with their content. It waits for cgo, also when every result was in the cache: a
// manifest without them would hold after a header changed.
func cHeaders(g *load.Graph) (headers []load.Header, known bool) {
	if !slices.ContainsFunc(g.Packages, func(p *load.Package) bool { return p.RunsCgo }) {
		return nil, true
	}
	if g.WaitCgo() != nil {
		return nil, false
	}
	known = !g.CgoFailed()
	seen := map[load.Header]bool{}
	for _, p := range g.Packages {
		known = known && !p.Built().HeadersUnknown
		for _, h := range p.Built().Headers {
			if !seen[h] {
				seen[h] = true
				headers = append(headers, h)
			}
		}
	}
	return headers, known
}

func mainModuleDirs(g *load.Graph) map[string]bool {
	dirs := map[string]bool{}
	for _, p := range g.Packages {
		if p.Module != nil && p.Module.Main && p.Module.Dir != "" {
			dirs[p.Module.Dir] = true
		}
	}
	return dirs
}

// rootModuleDirs are the main modules of the packages that a run lints. An
// import alone does not get a module of the workspace linted.
func rootModuleDirs(roots []*load.Package) map[string]bool {
	dirs := map[string]bool{}
	for _, p := range roots {
		if p.Module != nil && p.Module.Main && p.Module.Dir != "" {
			dirs[p.Module.Dir] = true
		}
	}
	return dirs
}

// procs returns n, or GOMAXPROCS when n is not positive.
func procs(n int) int {
	if n > 0 {
		return n
	}
	return runtime.GOMAXPROCS(0)
}

// timedFrom is the number of packages to analyze from which Options.Progress times the
// rules.
const timedFrom = 50

// SlowAfter is how long an analyzer, or the type check, runs on one package
// before the run says so: far longer than one takes unless something is wrong.
// Only tests change it.
var SlowAfter = 10 * time.Second

// slowWarning names on w the rule of the run whose analyzer is slow on a
// package, or the analyzer itself when it only serves rules. A nil analyzer
// is the type check.
func slowWarning(w io.Writer, checks []*linters.Check) func(*analysis.Analyzer, *load.Package) {
	if w == nil {
		return nil
	}
	return func(a *analysis.Analyzer, p *load.Package) {
		name := "the type check"
		if a != nil {
			name = a.Name
			if of := rulesOf(checks, a); len(of) > 0 {
				name = of[0].ID()
			}
		}
		fmt.Fprintf(w, "golyze: %s has been running on %s for %s\n", name, p.ID, SlowAfter)
	}
}

func stdTypesOf(g *load.Graph, tags []string) (*stdfacts.Types, error) {
	if os.Getenv("GOLYZE_STDFACTS") == "off" {
		return nil, nil
	}
	return stdfacts.LoadTypes(stdfacts.Key(g.Toolchain, g.GoEnv, tags))
}
