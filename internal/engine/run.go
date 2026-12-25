package engine

import (
	"bytes"
	"cmp"
	"encoding/gob"
	"errors"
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
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/stdfacts"
	"github.com/golyze/golyze/internal/suppress"
)

// manifest is what a no-change rerun compares and returns: every file and
// directory the previous run depended on, and its result.
type manifest struct {
	Written int64
	// Listing is the cache key of the go list output the run used.
	Listing cache.Key
	// Headers is the cache key of the listing texts of the files, or zero
	// when no file has one. Kept apart from Files, which a run with
	// no change decodes: a field more in each stamp cost such runs 2 to 4%.
	Headers cache.Key
	headers []headerStamp
	// DirNames is the cache key of the names in each directory of Dirs,
	// apart from Dirs for the same reason as Headers.
	DirNames cache.Key
	dirNames []nameStamp
	// Fixes is the cache key of the fixes of Issues, or zero when none has one,
	// apart from Issues for the same reason. Only a run that shows them reads it.
	Fixes cache.Key
	// Safe is the number of Issues with a safe fix, which a run that does not
	// read Fixes shows.
	Safe    int
	Files   []fileStamp
	Dirs    []dirStamp
	Issues  issueList
	Errors  []string
	Untyped []string
	// ModuleDirs, ModuleConfigs and Packages are those of the Result.
	ModuleDirs    []string
	ModuleConfigs map[string][]string
	Packages      map[string][]string
	// NotNeeded is that of the result.
	NotNeeded []report.NotNeeded
	// Tags, GoBuild and Tests are the builds of the run, Configs the golyze.yaml files
	// that apply to it, and OtherConfigs those of files that its build leaves
	// out: what the next run of edited files need not find again.
	Tags         []string
	GoBuild      string
	Tests        bool
	Configs      []string
	OtherConfigs []string
	// InBaseline and Moves are those of the Result. What the baselines were read from is
	// apart from Files and Dirs, since the listing stays valid when it changes.
	InBaseline  int
	Moves       []baseline.Move
	RecordFiles []fileStamp
	RecordDirs  []dirStamp
	// Suppressions are those of the Result.
	Suppressions []Suppression
	// Checked is that of the Result.
	Checked      int
	OtherModules []string
	Excluded     []string
	// Golyzes are the others that linted a part.
	Golyzes []golyzeWith
	// CgoFailed: cgo failed on a package of the run, or only the go command can
	// ask pkg-config for its flags. It can work for the next one, or differ,
	// without a change of what the manifest lists, so that run lints again.
	CgoFailed bool
	PkgConfig []load.PkgConfig
	// Views are those of the scope.
	Views []config.View
	// RuleLevels is that of the result.
	RuleLevels map[string]config.Level
	// TypeProblems are those of ruleTypes, which each run says again.
	TypeProblems []string
	// Unshown is that of the Result.
	Unshown []Unshown
	// SkippedUnread: the run passed over a file that another one, with the same
	// key, may fail for.
	SkippedUnread bool
}

type dirStamp struct {
	Path  string
	MTime int64
	// Mode is what modeOf makes of a directory's permissions.
	Mode uint32
}

func newDirStamp(path string, fi fs.FileInfo) dirStamp {
	return dirStamp{path, fi.ModTime().UnixNano(), modeOf(fi, 0o755)}
}

// modeOf is the permissions of a file, which decide whether go can read it and
// change without its modification time. Against the usual ones it is zero,
// which gob leaves out: a field more in each stamp cost a run with no change.
func modeOf(fi fs.FileInfo, usual fs.FileMode) uint32 {
	return uint32(fi.Mode().Perm() ^ usual)
}

// Run lints.
func Run(o Options) (*Result, error) {
	t0 := time.Now()
	logf := func(format string, args ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, "golyze: %6.0fms "+format+"\n", append([]any{float64(time.Since(t0).Microseconds()) / 1000}, args...)...)
		}
	}
	linters.HonorComments(o.HonorForeign)
	ed, err := newEdited(o.TempDir, o.Edited)
	if err != nil {
		return nil, err
	}
	defer ed.close()
	o.read = ed.reader(o.Overlay)
	done, err := linters.Overlay(o.Overlay, ed.cgo(o.Edited))
	if err != nil {
		return nil, err
	}
	defer done()
	lookup := ed.lookup(o.lookup())
	linters.Place = lookup.Place
	var store *cache.Store
	if o.CacheDir != "" {
		if store, err = cache.Open(o.CacheDir); err != nil {
			logf("cache off: %v", err)
			store = nil
		}
	}
	t, err := resolveTargets(o.Dir, lookup, o.Patterns)
	if err != nil {
		return nil, err
	}
	if t.none() {
		res := &Result{Unlinted: t.nothing(), OtherModules: t.otherModules(o.Dir, o.Patterns, nil)}
		if o.LeaveOutUnbuilt {
			res.LeftOut = slices.Sorted(maps.Keys(ed.files))
		}
		return res, nil
	}
	runKey := runKey(o, t)
	var prev *manifest
	// The manifest names the configuration by its file, which does not hold an
	// unsaved one: a later run with the file would return this run's issues.
	manifests := store != nil && !o.Fresh && !lookup.Unsaved() && len(o.Overlay) == 0
	others := newParts(o)
	defer others.stop()
	if manifests {
		prev = readManifest(store, runKey)
		if prev != nil && prev.SkippedUnread && !o.SkipUnread {
			prev = nil
		}
		// A part has its result in no manifest.
		if prev != nil && ed.none() && !o.Part && !o.Listed && prev.unchanged() && others.same(prev.Golyzes) && (!o.Fixes || prev.readFixes(store)) {
			logf("no change since the last run")
			warnTypes(o.Warn, prev.TypeProblems)
			res := &Result{Issues: prev.Issues, InBaseline: prev.InBaseline, Moves: prev.Moves, ModuleDirs: prev.ModuleDirs, ModuleConfigs: prev.ModuleConfigs, NotNeeded: prev.NotNeeded, Safe: prev.Safe, Checked: prev.Checked, OtherModules: prev.OtherModules, golyzes: prev.Golyzes}
			if res.Checked == 0 {
				res.Unlinted = t.nothing()
			}
			for _, e := range prev.Errors {
				res.Errors = append(res.Errors, errors.New(e))
			}
			res.Tags, res.GoBuild = prev.Tags, prev.GoBuild
			if o.Rules != nil {
				res.RuleLevels, res.Configs = prev.RuleLevels, prev.Configs
			}
			if o.Compare {
				res.Untyped, res.Configs, res.Suppressions = prev.Untyped, prev.Configs, prev.Suppressions
				res.Packages, res.Excluded, res.Unshown = prev.Packages, prev.Excluded, prev.Unshown
				for _, st := range prev.Files {
					res.Files = append(res.Files, st.Path)
				}
			}
			return res, nil
		}
	}
	manifests = manifests && ed.none()
	PrepareHeap()
	build := guessBuilds(o.Dir, lookup, t, prev)
	lopts := load.Options{Dir: o.Dir, Patterns: t.patterns, Tests: build.tests, Tags: build.tags, AsyncCgo: true, Overlay: o.Overlay, Edited: ed.files, TempDir: ed.root}
	if store != nil {
		lopts.CgoDir = cache.Cgo.In(o.CacheDir)
		// After a run of the same configuration, the cgo cache most likely
		// holds the files already (an edit of go-sqlite3's plain Go files
		// paid 6% wall time and 50% CPU time for the early listing).
		lopts.EarlyCgo = prev == nil && len(o.Overlay) == 0 && ed.none() // it lists the files on disk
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
			if sameListing(rg, edited, prevHeaders, ed.files) {
				g, listing = rg, prev.Listing
				// The names in every directory are as they were.
				lookup = lookup.Among(slices.Concat(append(slices.Collect(maps.Values(prev.ModuleConfigs)), prev.Configs, prev.OtherConfigs)...))
				logf("reused the package listing (%d edited files)", len(edited))
			} else {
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
		if ctxt, ok := load.BuildContext(lopts); ok && prev == nil && len(o.Overlay) == 0 {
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
		lopts.Tags, lopts.Tests = build.tags, build.tests
	}
	if lookup.Every() == nil && lopts.Tests {
		g.DropTests(func(dir string) bool {
			c, err := lookup.In(dir)
			return err == nil && c.IgnoresTests()
		})
	}
	if err := t.unmatched(lopts, g); err != nil {
		return nil, err
	}
	skippedUnread, err := unreadTargets(o, g, lopts.Tags)
	if err != nil {
		return nil, err
	}
	if err := t.narrow(lopts, g); err != nil {
		return nil, err
	}
	// Before other golyzes take their part of the roots.
	linted := checked(g.Roots)
	// The walk goes beside the checks, not after them. A comparison runs on
	// wider patterns than the run was given. A run without a change takes the
	// answer of the run before, which stamped every directory that this reads.
	var otherModules chan []string
	if !o.Part && !o.Compare {
		otherModules = make(chan []string, 1)
		mains := slices.Sorted(maps.Keys(rootModuleDirs(g.Roots)))
		go func() { otherModules <- t.otherModules(o.Dir, o.Patterns, mains) }()
	}
	placed, leftOutEdits, err := ed.place(g, o.LeaveOutUnbuilt)
	if err != nil {
		return nil, err
	}
	full, err := newScope(o, lookup, g.Roots)
	if err != nil {
		return nil, err
	}
	compared := moduleConfigs(lookup, g)
	if err := full.compare(compared, g); err != nil {
		return nil, err
	}
	if n := len(full.configs); n > 1 {
		logf("%d configurations apply", n)
	}
	if !o.ExamplesHold && !o.Part {
		// Before the examples, which fail because of a wrong name.
		if err := full.checkNames(); err != nil {
			return nil, &ConfigError{err}
		}
		if n, err := full.checkExamples(store); err != nil {
			return nil, &ConfigError{err}
		} else if n > 0 {
			logf("checked the examples of %d pattern rules", n)
		}
	}
	if !o.Part { // whose configurations are not all known yet
		if err := listRuleTypes(full, g, lopts); err != nil {
			return nil, err
		}
	}
	readBaselines := startBaselines(o, g)
	files := sync.OnceValue(func() *writable { return newWritable(g, ed) })
	var notNeeded []report.NotNeeded
	if !o.Part {
		// Of all roots together: what one of them needs is not to be removed.
		notNeeded = full.retire(g.Roots)()
	}
	g.Sources = g.Sources.Overlaid(o.Overlay)
	ft := newFiles(prev)
	if lostHeaders {
		ft = newFiles(nil) // reads every file again, for its header
	}
	ft.overlay = o.Overlay
	ft.prevHeaders = prevHeaders
	ft.sources = g.Sources
	var reads *linterReads
	if !o.Part {
		reads = newLinterReads(full)
	}
	inputs := sync.OnceValue(func() *listingInputs { return newListingInputs(g, lopts) })
	if manifests && !o.Part && len(full.elsewhere) > 0 {
		// Before another golyze reads them: stamped at the end, a file edited
		// during the run would go with the findings of its text before.
		sources, rest := dependedOn(inputs(), full)
		ft.hashAll(sources)
		ft.hashAll(rest)
		for _, p := range g.Roots {
			reads.key(p, cache.Key{})
		}
	}
	everyRoot := g.Roots
	// From here on, g.Roots are the packages that this golyze lints.
	configs, elsewhere, err := others.divide(full, g)
	if err != nil {
		return nil, err
	}
	typesFor, typesOf := full, everyRoot
	if o.Part {
		reads = newLinterReads(configs) // full can lack the options of a part
		if err := listRuleTypes(configs, g, lopts); err != nil {
			return nil, err
		}
		typesFor, typesOf = configs, g.Roots
	}
	if prev == nil || prev.Fixes != (cache.Key{}) {
		// It takes milliseconds, for which the end of an edit run would wait.
		go files()
	}
	if len(elsewhere) > 0 {
		logf("%d other golyzes lint the packages that need their Go rules; %d packages are left", len(elsewhere), len(g.Roots))
	} else if o.Part {
		logf("this golyze lints the %d packages that need the Go rules of %s", len(g.Roots), strings.Join(GoRuleModules, ", "))
	}
	if configs != full || o.Part {
		configs.retire(g.Roots)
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
			dirs = inputs().stampDirs(full.configs)
			ft.hashAll(slices.Concat(dirs.leftOut, dirs.invalid))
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
	if stdTypes != nil {
		linters.SetStdExport(stdTypes.Package)
	}
	sizes := types.SizesFor("gc", goarchOf(g))
	named := newRuleTypes(o, typesFor, typesOf, ruleTypesFrom{g, ft, stdTypes, sizes})
	named.serve(configs)
	var bundle *stdfacts.Bundle
	// The bundle has no facts of a repository's Go rule, whose name can be
	// that of an analyzer it has. They are computed next to those it has.
	var known []*analysis.Analyzer
	unknown := false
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
		logf("standard library facts %q: %v", key, bundle != nil)
	}
	shippedFacts := func(p *load.Package) ([]byte, bool) {
		if bundle == nil || !p.Standard || p.ForTest != "" {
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
	roots := map[*load.Package]bool{}
	for _, r := range g.Roots {
		roots[r] = true
	}
	order := needed(g)
	again := newReruns(configs, g.Roots)
	reruns, rerunRequired := again.driver()
	var honor *honoring
	if o.HonorForeign {
		honor = newHonoring(o, configs, len(reruns) > 0)
	}
	if len(reruns) > 0 {
		logf("options differ between files: checks run with up to %d sets of options", len(reruns)+1)
	}
	state := make(map[*load.Package]*pkgState, len(order))
	goModInKey := slices.ContainsFunc(checks, func(c *linters.Check) bool { return !c.IgnoresGoMod })
	var lookups sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, lookupLimit)
	for _, p := range order {
		st := &pkgState{}
		state[p] = st
		_, shipped := shippedFacts(p)
		if shipped && !unknown {
			// The bundle is fixed per toolchain, so its key stands for
			// both the API and the facts.
			st.decided, st.bundled = true, true
			st.api = cache.NewHasher("stdapi").String(bundle.Key).String(p.ID).Sum()
			st.digest = st.api
			continue
		}
		cfgKey := factsKey
		if roots[p] {
			cfgKey = rootKey(p)
		}
		var plainKey cache.Key
		if honor != nil {
			plainKey = honor.plainKey(p, roots[p])
		}
		lookups.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			if honor != nil && !honor.matters(p, roots[p]) {
				cfgKey = plainKey
			}
			if roots[p] {
				cfgKey = named.key(p, reads.key(p, cfgKey))
			}
			src, ok := sourceHash(p, g, ft, goModInKey)
			// The entry of a package with shipped facts holds only the others.
			k := cache.NewHasher("pkg").Key(cfgKey).Key(buildKey).Key(src).String(p.ID).Int(boolInt(roots[p])).Int(boolInt(shipped)).Sum()
			var e *pkgEntry
			if ok {
				e = readEntry(store, k)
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
	skipUnreferenced(g, order, state)

	res := &Result{NotNeeded: notNeeded, LeftOut: leftOutEdits}
	var timer *driver.Timer
	if o.Timing {
		res.Times = &Times{timed: map[string]bool{}, all: map[string]bool{}}
		for _, p := range everyRoot {
			res.Times.all[timePackage(p)] = true
		}
		res.Times.checks, timer = checks, &res.Times.timer
	}
	var all []report.Issue
	var writes sync.WaitGroup
	// Deferred, because a run that fails must not write to the cache after it
	// returned either.
	defer writes.Wait()
	// A thousand writes at once into the cache's few directories took
	// longer than the same writes a few at a time (APFS serializes changes
	// to a directory).
	writeSem := make(chan struct{}, 8)
	proc := &report.Processor{Generated: report.GeneratedStrict, Nolint: o.HonorForeign, UniqByLine: true, Fset: fset, ReadFile: o.read, Aliases: linters.Aliases()}
	cut := newRefCutoff(order, state, g.GoEnv["GOMODCACHE"], slices.ContainsFunc(checks, func(c *linters.Check) bool { return c.FindsByName }), goRuleHeld(checks), logf)
	if cut.wide {
		logf("Go rules may look up what the source does not refer to, so every API change of a dependency and every edit of go.mod checks a package again: %s", heldReasons())
	}
	if store != nil {
		// Entries are written while facts are encoded, and gob numbers a type
		// when it first encodes it. Numbered here, theirs cannot shift those of
		// the types a fact's own GobEncode uses (inline's), whose bytes are digested.
		_ = gob.NewEncoder(io.Discard).Encode(&pkgEntry{})
		_ = gob.NewEncoder(io.Discard).Encode([]storedFix{})
	}
	waves := 0
	for {
		var misses []*load.Package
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
			case ready && (valid(st.entry, depRefs(p, state)) || cut.validThroughRefs(p)):
				st.decided = true
				st.api, st.digest, st.facts = st.entry.API, st.entry.FactsDigest, st.entry.Facts
				st.issues, st.named, st.uses, st.foreign, st.untyped = st.entry.Issues, st.entry.Named, st.entry.Uses, st.entry.Foreign, st.entry.Untyped
				st.atShadow = st.entry.Unshown
				if st.rewrite && store != nil {
					e := *st.entry
					e.Deps = depRefs(p, state)
					e.Refs = st.refs
					key := st.key
					writes.Go(func() {
						writeSem <- struct{}{}
						writeEntry(store, key, &e)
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
		w := newWave(misses, wroots)
		w.finish = func(p *load.Package, f driver.Finished) {
			st := state[p]
			st.skipped = f.Skipped
			st.pruned, st.deps = f.Pruned, f.Kept
			cut.finish(p, f)
			st.untyped = f.Unit.Untyped()
			st.facts, st.digest = f.Facts, f.FactsDigest
			if placed[p] {
				st.errors = ed.typeErrors(fset, f.Unit.TypeErrors)
			}
			if roots[p] {
				st.suppressions = configs.readSuppressions(o, f.Unit, fset)
			}
		}
		w.filter = func(p *load.Package, f driver.Finished) {
			st := state[p]
			fileMap := map[string]*ast.File{}
			for _, file := range f.Unit.Files {
				fileMap[fset.PositionFor(file.Package, false).Filename] = file
			}
			decls := newDeclFinder(f.Unit, fset)
			proc.Files, proc.Ignore, proc.Place = fileMap, st.suppressions.covers, decls.at
			var issues []report.Issue
			issues, st.unshown, st.atShadow = configs.unitIssues(f.Unit, fset, f.Diagnostics, st.suppressions, again, proc.IsGenerated)
			issues, st.named = nameFindings(issues, p, proc.IsGenerated)
			// A //nolint in the file that a //line directive names is not in what
			// honoring.matters looks at.
			if o.HonorForeign && slices.ContainsFunc(issues, func(is report.Issue) bool { return !slices.Contains(p.Sources, is.Pos.Filename) }) {
				st.suppressions.elsewhere = true
			}
			st.issues = proc.Filter(issues)
			// Past the filters, so that no package that does not compile, or is
			// skipped, passes without a word. They also drop the errors in a
			// generated or ignored file.
			reasons := missingTypeIssues(f.Unit, fset)
			if !slices.ContainsFunc(st.issues, func(is report.Issue) bool { return is.Rule == typecheckRule || is.Rule == syntaxRule }) {
				// cgo's output is no file to report: an error can stay there below
				// a //line directive, and a golyze cache inside the module makes
				// packages of it.
				errs := slices.DeleteFunc(compileIssues(f.Unit, fset), func(is report.Issue) bool {
					return !report.ShowsIn(is.Pos.Filename) || cgoWrote(f.Unit, fset, is.Pos.Filename)
				})
				if len(errs) > 0 {
					reasons = errs
				}
			}
			if is := configs.skippedIssue(f.Unit, reasons, proc); is != nil {
				is.Place = decls.at(is.Written())
				st.issues = append(st.issues, *is)
			}
			st.foreign = st.suppressions.reportedForeign(decls)
			st.uses = st.suppressions.uses(decls)
		}
		w.settle = func(p *load.Package, f driver.Finished) {
			st := state[p]
			sup := st.suppressions
			st.suppressions = nil // holds the package's syntax
			cut.settle(p, f)
			// No later run has an edited file at the same place.
			if store == nil || placed[p] || !f.Clean || len(st.unshown) > 0 || f.Unit.Types == nil || st.key == (cache.Key{}) {
				return
			}
			// What cgo needs can appear where no key looks, such as a header
			// that a system package installs.
			if g.LacksCgo(p) || named.brokenFor(p) {
				return
			}
			if roots[p] {
				if sup.elsewhere {
					return
				}
				for _, is := range st.issues {
					// Its key has the text of go.mod too, for the rules that read it.
					if !slices.Contains(p.Sources, is.Pos.Filename) && (configs.goMods[p] == nil || is.Pos.Filename != filepath.Join(p.Module.Dir, "go.mod")) {
						return
					}
				}
			}
			// An analyzer can read a file from the disk all the same, and what it
			// finds then must not outlive the overlay.
			if slices.ContainsFunc(p.Sources, func(name string) bool { return o.Overlay[name] != nil }) {
				return
			}
			e := &pkgEntry{Deps: depRefs(p, state), API: st.api, FactsDigest: st.digest, Facts: st.facts, Issues: st.issues, Named: st.named, Uses: st.uses, Foreign: st.foreign, Unshown: st.atShadow, Untyped: st.untyped}
			pr := cut.refsOf(p)
			key := st.key
			writes.Go(func() {
				writeSem <- struct{}{}
				if pr != nil {
					e.Refs = cut.fillRefs(pr)
				}
				writeEntry(store, key, e)
				<-writeSem
			})
		}
		dr := driver.Run(g, driver.Options{
			Fset: fset, Preparse: pre, ReadFile: o.read, Sizes: sizes, Procs: o.Procs, Analyzers: analyzers, Select: configs.selection(), Timer: timer, Labels: o.Labels,
			Slow: slowWarning(o.Warn, checks), SlowAfter: SlowAfter,
			Roots: wroots, Compute: compute, Maybe: maybe, Finished: w.done,
			Reruns: reruns, RerunRequired: rerunRequired,
			// A Go rule that may look any name up must not find a package empty.
			Prune:  !cut.wide,
			Refers: cut.records,
			// The processor drops every diagnostic in these files.
			Skip: ast.IsGenerated, Local: linters.Local(), Views: linters.Views(),
			// Export data leaves out what importers cannot reach, and a rule that
			// lists all facts would miss those about it.
			StdTypes: func(p *load.Package) []byte {
				if stdTypes == nil || p.ForTest != "" || unknown && cut.wide {
					return nil
				}
				return stdTypes.Package(p.PkgPath)
			},
			StdFacts: shippedFacts,
			Facts: func(p *load.Package) ([]byte, bool) {
				if st := state[p]; st != nil && st.decided && !st.skipped {
					return st.facts, true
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
		skipped := 0
		for _, p := range misses {
			if state[p].skipped {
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
		for _, p := range misses {
			state[p].decided = true
			res.Errors = append(res.Errors, state[p].unshown...)
		}
		// The variants of a package report the same.
		res.Errors = distinctErrors(res.Errors)
	}
	if err := <-leftOut; err != nil {
		return nil, err
	}
	manifests = manifests && !full.aside.unread
	// whole has what the packages report, also when only files are reported.
	var whole []report.Issue
	var uses, wholeUses []ruleUse
	var foreign, wholeForeign []foreignComment
	add := func(p *load.Package, found partPackage) {
		here := t.report(p, found)
		all, uses, foreign = append(all, here.Issues...), append(uses, here.Uses...), append(foreign, here.Foreign...)
		whole, wholeUses, wholeForeign = append(whole, found.Issues...), append(wholeUses, found.Uses...), append(wholeForeign, found.Foreign...)
		if o.Compare {
			res.Unshown = append(res.Unshown, found.Unshown...)
		}
	}
	if o.Listed {
		res.Listed, res.TypeErrors = packagesOf(g, roots, state)
	}
	var untyped []string
	if o.Compare || o.Part || o.Listed {
		untyped = ed.originals(untypedFiles(g, state))
	}
	lacks, cgoFailed := lacking(state, ""), g.CgoFailed()
	typeProblems := named.problems
	if o.Part {
		res.Part = partOf(ed, configs, g.Roots, state, lacks, untyped, res)
		res.Part.TypeProblems = typeProblems
		res.Part.CgoFailed = cgoFailed
		if o.Fresh {
			res.Part.Seen = newSeen(configs, lintedFiles(configs, g, state, ft), g, state)
		}
	} else {
		for _, p := range order {
			if roots[p] {
				add(p, ed.report(foundIn(p, state, configs.tested[p], lacks)))
			}
		}
	}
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
		typeProblems = append(typeProblems, found.typeProblems...)
		untyped = append(untyped, found.untyped...)
		slices.Sort(untyped)
		res.Errors = distinctErrors(append(res.Errors, found.errors...))
		res.golyzes, saw = golyzesOf(elsewhere), found.seen
	}
	slices.Sort(typeProblems)
	typeProblems = slices.Compact(typeProblems)
	if !o.Part { // whose problems the run that it is a part of says
		warnTypes(o.Warn, typeProblems)
	}
	// A run that honors the comments can share the cache entries of others.
	if !o.HonorForeign {
		all = append(all, foreignSuppressions(lookup, foreign, all)...)
		whole = append(whole, foreignSuppressions(lookup, wholeForeign, whole)...)
	} else {
		// Its rule reports nothing then. The entries say what is so without that.
		aboutForeign := func(u ruleUse) bool { return u.Rule == linters.ForeignSuppression }
		uses, wholeUses = slices.DeleteFunc(uses, aboutForeign), slices.DeleteFunc(wholeUses, aboutForeign)
	}
	// After an error some analyzers may not have run.
	if len(res.Errors) == 0 && !o.Part {
		all = append(all, unusedSuppressions(lookup, uses, o.read)...)
		whole = append(whole, unusedSuppressions(lookup, wholeUses, nil)...)
	}
	keepWritable(files, all)
	keepCovering(o.read, commentedFiles(wholeUses, whole), all)
	res.All = all
	// Whatever hides findings of the whole run does so here, before Finish
	// keeps one per line.
	records, err := readBaselines()
	if err != nil {
		return nil, err
	}
	var suppressed, counted []Suppression
	if o.Compare || len(records) > 0 {
		counted = suppressionsOf(lookup, wholeUses)
		leftOut := leftOutSuppressions(o, full, lookup, g, counted)
		suppressed, counted = append(suppressionsOf(lookup, uses), leftOut...), append(counted, leftOut...)
		sortSuppressions(suppressed)
	}
	res.ModuleConfigs = compared
	rules := res.RuleReader()
	weakened, missing, err := records.compareConfigs(o, res.ModuleConfigs, rules)
	if err != nil {
		return nil, err
	}
	unapproved, above := records.unapproved(o, suppressed, counted, missing)
	// A comparison matches all findings, and narrows them itself.
	var only []string
	if !o.Compare {
		only = o.Rules
	}
	if only != nil && !slices.Contains(only, linters.NewSuppression) {
		above = nil // nor where their entries may have been before
	}
	all, hidden, moves := records.hide(report.OnlyRules(all, only), whole, above)
	// Nothing hides these, neither a comment, nor `ignores`, nor the record.
	all = report.OnlyRules(slices.Concat(all, unapproved, weakened), only)
	res.InBaseline, res.Moves = len(report.Distinct(hidden)), moves
	if o.Listed {
		res.Hidden, res.Untyped = hidden, untyped
	}
	res.Linted = func() []File { return lintedFiles(configs, g, state, ft) }
	if o.Fresh && !o.Part {
		all := newSeen(configs, res.Linted(), g, state)
		for _, s := range saw {
			all.add(s)
		}
		all.spread(everyRoot)
		res.sight = newSight(lookup, all, wholeUses)
	}
	res.Build = Build{GOOS: g.GoEnv["GOOS"], GOARCH: goarchOf(g), Modules: mainModules(g)}
	res.Tags, res.GoBuild = lopts.Tags, goBuild(g, lopts.Tags)
	res.ModuleDirs = slices.Sorted(maps.Keys(mainModuleDirs(g)))
	res.Checked = linted
	if o.Rules != nil && !o.Part {
		if res.RuleLevels, err = ruleLevels(o, t, full, everyRoot, lopts.Tags); err != nil {
			return nil, err
		}
		res.Configs = full.paths()
	}
	if otherModules != nil {
		res.OtherModules = <-otherModules
	}
	if linted == 0 {
		res.Unlinted = t.nothing()
	}
	if o.Compare {
		sources, others := dependedOn(inputs(), full)
		res.Issues, res.Files = report.Distinct(all), append(sources, others...)
		res.Untyped, res.Configs, res.Suppressions = untyped, full.paths(), suppressed
		res.Unshown = distinctUnshown(res.Unshown)
		res.Packages = modulePackages(g)
		for _, p := range g.Packages {
			if p.Target {
				res.Excluded = append(res.Excluded, p.Ignored...)
			}
		}
		res.Files = ed.originals(res.Files)
	} else {
		res.Issues = proc.Finish(all)
		for i := range res.Issues {
			// A run with no change need not decode it.
			res.Issues[i].Place = report.Place{}
		}
	}
	res.Safe = countSafe(res.Issues)
	logf("reported %d issues after %d waves", len(res.Issues), waves)
	if manifests {
		m := &manifest{Written: time.Now().UnixNano(), Issues: res.Issues, NotNeeded: res.NotNeeded, Safe: res.Safe, Untyped: res.Untyped, Tags: lopts.Tags, GoBuild: res.GoBuild, Tests: lopts.Tests, Configs: full.paths(), OtherConfigs: full.aside.configs, Golyzes: res.golyzes, InBaseline: res.InBaseline, Moves: res.Moves, ModuleDirs: res.ModuleDirs, ModuleConfigs: res.ModuleConfigs, Packages: res.Packages, Suppressions: res.Suppressions, CgoFailed: cgoFailed || !answered, PkgConfig: pkgConfig, Excluded: res.Excluded, Checked: res.Checked, OtherModules: res.OtherModules, RuleLevels: res.RuleLevels, SkippedUnread: skippedUnread, TypeProblems: typeProblems, Unshown: res.Unshown}
		for _, e := range res.Errors {
			m.Errors = append(m.Errors, e.Error())
		}
		dirs := <-dirStamps
		m.record(inputs(), ft, full, dirs)
		reads.stamp(m, dirs)
		records.stamp(m)
		rules.stamp(m)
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

// untypedFiles lists the files that only roots with missing types hold (see
// pkgState.untyped):
// a package and its test variants share files.
func untypedFiles(g *load.Graph, state map[*load.Package]*pkgState) []string {
	typed := map[string]bool{}
	for _, p := range g.Roots {
		if !state[p].untyped {
			for _, f := range p.Sources {
				typed[f] = true
			}
		}
	}
	var files []string
	for _, p := range g.Roots {
		if state[p].untyped {
			for _, f := range p.Sources {
				if !typed[f] {
					files = append(files, f)
				}
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

func missingTypeIssues(u *check.Unit, fset *token.FileSet) []report.Issue {
	unadjust := unadjuster(u, fset)
	var out []report.Issue
	for _, m := range u.MissingTypes {
		out = append(out, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: m.Msg, Pos: diagPosition(fset, m.Pos, false, unadjust), CgoFailed: u.LostToCgo})
	}
	return out
}

// skippedIssue returns the one of the reasons why u does not compile, or was
// not analyzed, that is reported when the filters left none: the first outside
// the files golyze reports nothing in, or else the first of all. It returns nil
// without a reason, and for a package that has only ignored files.
func (s *scope) skippedIssue(u *check.Unit, reasons []report.Issue, proc *report.Processor) *report.Issue {
	c := s.files[u.Pkg]
	if len(reasons) == 0 || !slices.ContainsFunc(u.Pkg.Sources, func(name string) bool { return !c.Ignored(name) }) {
		return nil
	}
	report.Sort(reasons)
	i := slices.IndexFunc(reasons, func(is report.Issue) bool {
		return !c.Ignored(is.Pos.Filename) && !proc.IsGenerated(is.Pos.Filename)
	})
	return &reasons[max(i, 0)]
}

// errorRank puts syntax and type errors before the findings of every linter.
const errorRank = -1

// compileIssues are the syntax and type errors of u, and what else go refuses
// it for.
func compileIssues(u *check.Unit, fset *token.FileSet) []report.Issue {
	unadjust := unadjuster(u, fset)
	var issues []report.Issue
	for i, e := range u.ParseErrors {
		issues = append(issues, report.Issue{Rule: syntaxRule, Linter: "typecheck", Level: "error", Text: syntaxText(e), Pos: syntaxPosition(e), Order: [2]int{errorRank, i}})
	}
	for i, e := range u.TypeErrors {
		issues = append(issues, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: e.Msg, Pos: errorPosition(u, e, unadjust), Order: [2]int{errorRank, i}, CgoFailed: u.LostToCgo})
	}
	for i, e := range u.GoErrors {
		issues = append(issues, report.Issue{Rule: typecheckRule, Linter: "typecheck", Level: "error", Text: e.Msg, Pos: errorPosition(u, e, unadjust), Order: [2]int{errorRank, len(u.TypeErrors) + i}})
	}
	return issues
}

// unitIssues turns one linted package's errors and diagnostics into issues
// at their configured levels, with the findings about its suppression
// comments. A Go rule's diagnostic at warning or error that golyze cannot show
// is an error instead, one for each rule: dropped, it would make the code look
// clean. At shadow it is an Unshown, also one for each rule.
func (s *scope) unitIssues(u *check.Unit, fset *token.FileSet, diags []driver.Diagnostic, sup *suppressions, again *reruns, generated func(file string) bool) ([]report.Issue, []error, []Unshown) {
	unshown, atShadow := map[string]string{}, map[string]string{}
	issues := append(sup.findings(), compileIssues(u, fset)...)
	unadjust := unadjuster(u, fset)
	for _, d := range diags {
		// A built-in check and a Go rule can have the same analyzer.
		for _, chk := range linters.ChecksOf(d.Analyzer) {
			pos := diagPosition(fset, d.Pos, chk.Linter.PhysicalPos, unadjust)
			if !again.applies(u.Pkg, chk, d, pos.Filename, fset.PositionFor(d.Pos, false).Filename) {
				continue
			}
			// Another configuration can turn chk on, or mean another rule by its ID.
			c := s.of(pos.Filename, u.Pkg)
			if !s.on(c, chk) || s.retired[u.Pkg][chk] {
				continue
			}
			// Built-in linters report in other files too, such as asmdecl in
			// assembly, which golangci-lint drops.
			if chk.Linter.Name == "local" && !report.ShowsIn(pos.Filename) {
				// Without a position, the files of the package say whether the
				// rule's findings are wanted.
				files, at := []string{pos.Filename}, fmt.Sprintf("at %s, which is not in a Go file", pos)
				if pos.Filename == "" {
					files, at = u.Pkg.Sources, "without a position"
				}
				level := config.Off
				for _, name := range files {
					if !c.Ignored(name) && !generated(name) {
						level = max(level, c.LevelFor(chk.ID(), name))
					}
				}
				if level > config.Off {
					texts := unshown
					if level < config.Warning {
						texts = atShadow
					}
					text := fmt.Sprintf("%s: %s: cannot show a finding %s (the rule has to report it in a Go file): %q", u.Pkg.PkgPath, chk.ID(), at, d.Message)
					// The least, since an analyzer can report in the order of a map.
					if old, ok := texts[chk.ID()]; !ok || text < old {
						texts[chk.ID()] = text
					}
				}
				continue
			}
			lvl := c.LevelFor(chk.ID(), pos.Filename)
			if lvl == config.Off {
				continue
			}
			rank := chk.Rank()
			is := report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(), Text: chk.Text(d.Message), Hint: cmp.Or(attachedHint(d.Diagnostic), chk.Hint), Pos: pos, End: endOf(u, fset, d.Pos, d.End, pos, chk.Linter.PhysicalPos, unadjust, sup.read), Source: sup.source(d.Pos), Order: [2]int{rank}}
			if about, ok := strings.CutPrefix(d.Category, linters.AboutPrefix); ok {
				is.About = about
			}
			is.SetFix(fixOf(c, u, fset, chk, d.Diagnostic, pos.Filename))
			issues = append(issues, is)
			// Related information becomes issues of its own, as golangci-lint
			// prints it, so suppressions and the baseline can address it.
			for i, rel := range d.Related {
				rpos, source := unadjust(fset.PositionFor(rel.Pos, true)), sup.source(rel.Pos)
				end := endOf(u, fset, rel.Pos, rel.End, rpos, false, unadjust, sup.read)
				if rpos.Filename != pos.Filename {
					rpos, source, end = pos, is.Source, is.End
				}
				issues = append(issues, report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(),
					Text: d.Analyzer.Name + "(related information): " + rel.Message, Pos: rpos, End: end, Source: source, Order: [2]int{rank, i + 1}})
			}
		}
	}
	kept := issues[:0]
	for _, is := range issues {
		if !s.of(is.Pos.Filename, u.Pkg).Ignored(is.Pos.Filename) {
			kept = append(kept, is)
		}
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(unshown)) {
		errs = append(errs, errors.New(unshown[id]))
	}
	var left []Unshown
	for _, id := range slices.Sorted(maps.Keys(atShadow)) {
		left = append(left, Unshown{Rule: id, Package: u.Pkg.PkgPath, Text: atShadow[id]})
	}
	return kept, errs, left
}

// endOf returns the end of a finding from from to to that is placed at pos, or
// zero without one: none is given, or a //line directive puts it in another
// file or before the start.
func endOf(u *check.Unit, fset *token.FileSet, from, to token.Pos, pos token.Position, physical bool, unadjust func(token.Position) token.Position, read func(string) ([]byte, error)) report.End {
	if to <= from || fset.File(to) != fset.File(from) {
		return report.End{}
	}
	// diagPosition takes a position in a file that is not Go as written, which
	// would hide that only the end is in one.
	if !physical && fset.PositionFor(to, true).Filename != fset.PositionFor(from, true).Filename {
		return report.End{}
	}
	end := diagPosition(fset, to, physical, unadjust)
	if end.Filename != pos.Filename || pos.Column < 1 || end.Column < 1 || end.Line < pos.Line || end.Line == pos.Line && end.Column <= pos.Column {
		return report.End{}
	}
	if f := fset.File(from); !slices.Contains(u.Pkg.Sources, f.Name()) && !asWritten(f, from, to, pos, end, read) {
		return report.End{}
	}
	return report.End{Line: end.Line, Column: end.Column}
}

// asWritten says whether the code from from to to in f, cgo's output, is the
// text from pos to end of the file that cgo read. It is not where cgo rewrote
// some of it, and the columns after that can be wrong: around a call with a
// pointer check it writes a function and does not say where the code after it
// is.
func asWritten(f *token.File, from, to token.Pos, pos, end token.Position, read func(string) ([]byte, error)) bool {
	output, err := read(f.Name()) // f can also be the file that cgo read
	if err != nil || f.Offset(to) > len(output) {
		return false
	}
	source, err := read(pos.Filename)
	if err != nil {
		return false
	}
	offset := func(p token.Position) int {
		at := 0
		for range p.Line - 1 {
			next := bytes.IndexByte(source[at:], '\n')
			if next < 0 {
				return len(source) + 1
			}
			at += next + 1
		}
		return at + p.Column - 1
	}
	start, stop := offset(pos), offset(end)
	return start <= stop && stop <= len(source) && bytes.Equal(source[start:stop], output[f.Offset(from):f.Offset(to)])
}

// cgoWrote reports whether the file of u is one that cgo wrote.
func cgoWrote(u *check.Unit, fset *token.FileSet, name string) bool {
	return slices.ContainsFunc(u.Files, func(f *ast.File) bool {
		return fset.PositionFor(f.Package, false).Filename == name && len(f.Comments) > 0 &&
			f.Comments[0].List[0].Text == "// Code generated by cmd/cgo; DO NOT EDIT."
	})
}

// errorPosition places a type error as diagPosition places a diagnostic. That
// can be in cgo's output, which golyze shows nothing of; the error is then at
// the same line of the file cgo read, since cgo keeps the lines.
func errorPosition(u *check.Unit, e types.Error, unadjust func(token.Position) token.Position) token.Position {
	pos := diagPosition(e.Fset, e.Pos, false, unadjust)
	// A name in a directive of cgo can differ from that in Sources by symbolic
	// links, so what says that pos is in cgo's output is that it is physical.
	if !u.Pkg.Compiled || pos.Filename != e.Fset.PositionFor(e.Pos, false).Filename || slices.Contains(u.Pkg.Sources, pos.Filename) {
		return pos
	}
	i := slices.IndexFunc(u.Files, func(f *ast.File) bool { return e.Fset.File(f.Pos()) == e.Fset.File(e.Pos) })
	if i < 0 {
		return pos
	}
	// The header cgo writes ends in a directive that names the file it read,
	// by its path without symbolic links.
	written, raw := e.Fset.PositionFor(u.Files[i].Package, true), e.Fset.PositionFor(u.Files[i].Package, false)
	base := filepath.Base(written.Filename)
	if j := slices.IndexFunc(u.Pkg.Sources, func(src string) bool { return filepath.Base(src) == base }); j >= 0 {
		return token.Position{Filename: u.Pkg.Sources[j], Line: pos.Line - (raw.Line - written.Line), Column: pos.Column}
	}
	return pos
}

// syntaxText is the message of a syntax error without the position, which the
// finding has. It keeps what go/scanner says about the errors after the first.
func syntaxText(err error) string {
	if pos := errPos(err); pos.IsValid() {
		return strings.TrimPrefix(err.Error(), pos.String()+": ")
	}
	return err.Error()
}

// syntaxPosition places a syntax error as diagPosition places a diagnostic.
func syntaxPosition(err error) token.Position {
	pos := errPos(err)
	var parse *check.ParseError
	if filepath.Ext(pos.Filename) != ".go" && errors.As(err, &parse) {
		return parse.Written
	}
	return pos
}

// attachedHint returns the hint a Go rule gave d with golyze's hint package,
// which has the reasons for this form (../../hint/hint.go).
func attachedHint(d analysis.Diagnostic) string {
	for _, f := range d.SuggestedFixes {
		if text, ok := strings.CutPrefix(f.Message, "hint: "); ok && len(f.TextEdits) == 0 {
			return text
		}
	}
	return ""
}

// diagPosition places a diagnostic where golangci-lint does: at the
// position a //line directive assigns, unless that names a file other than
// a .go file, or the linter's wrapper reports the physical position.
func diagPosition(fset *token.FileSet, p token.Pos, physical bool, unadjust func(token.Position) token.Position) token.Position {
	pos := fset.PositionFor(p, true)
	if physical || filepath.Ext(pos.Filename) != ".go" {
		return fset.PositionFor(p, false)
	}
	return unadjust(pos)
}

// unadjuster maps positions back to the physical ones in the files whose
// package clause a //line directive moves to another file name, as
// golangci-lint's filename_unadjuster does: an issue under that name is
// placed by its offset in the file. cgo's output is left out: its
// directives point back at the source, and golangci-lint skips it, as its
// copies in the build cache have no .go suffix.
func unadjuster(u *check.Unit, fset *token.FileSet) func(token.Position) token.Position {
	var m map[string]*token.File
	for _, f := range u.Files {
		adj := fset.PositionFor(f.Pos(), true).Filename
		raw := fset.PositionFor(f.Pos(), false).Filename
		if adj != "" && adj != raw && strings.HasSuffix(raw, ".go") && slices.Contains(u.Pkg.Sources, raw) {
			if m == nil {
				m = map[string]*token.File{}
			}
			m[adj] = fset.File(f.Pos())
		}
	}
	return func(pos token.Position) token.Position {
		if tf := m[pos.Filename]; tf != nil && pos.Offset <= tf.Size() {
			return fset.PositionFor(tf.Pos(pos.Offset), false)
		}
		return pos
	}
}

func logSpent(w io.Writer, dr *driver.Result) {
	for _, kind := range []string{"root", "dep", "std"} {
		fmt.Fprintf(w, "golyze:   %-5s parse %7.1fms  check %7.1fms  analyze %7.1fms\n", kind,
			ms(dr.Spent[[2]string{kind, "parse"}]), ms(dr.Spent[[2]string{kind, "check"}]), ms(dr.Spent[[2]string{kind, "analyze"}]))
	}
}

// readOverlaid reads the files of a run from its overlay and else from disk.
func readOverlaid(overlay map[string][]byte) func(string) ([]byte, error) {
	if len(overlay) == 0 {
		return os.ReadFile
	}
	return func(name string) ([]byte, error) {
		if b, ok := overlay[name]; ok {
			return b, nil
		}
		return os.ReadFile(name)
	}
}

// lintedFiles lists the files of the roots that their golyze.yaml does not ignore,
// sorted.
func lintedFiles(configs *scope, g *load.Graph, state map[*load.Package]*pkgState, ft *files) []File {
	list := map[string]File{}
	for _, p := range g.Roots {
		analyzed := state[p] != nil && !state[p].untyped
		for _, name := range p.Sources {
			f, ok := list[name]
			switch {
			case ok:
				f.Analyzed = f.Analyzed && analyzed
			case configs.files[p].Ignored(name):
				continue
			default:
				f = File{Path: name, Analyzed: analyzed}
				f.hash, _ = ft.hash(name)
			}
			list[name] = f
		}
	}
	return slices.SortedFunc(maps.Values(list), func(a, b File) int { return strings.Compare(a.Path, b.Path) })
}

// BinaryID identifies the running golyze build, since rules change with it.
func BinaryID() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return binaryIDOf(exe)
}

// binaryIDOf resolves links because an upgrade with Nix changes nothing else:
// every file in its store has the same modification time, and two builds can
// have the same size. macOS reports the link as the path of the executable.
func binaryIDOf(exe string) string {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return exe
	}
	return fmt.Sprintf("%s %d %d", exe, fi.Size(), fi.ModTime().UnixNano())
}

// relevantEnv lists the environment that can change what go list reports
// or how golyze runs.
func relevantEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if name == "GOTMPDIR" {
			continue // golyze lsp has another one for each check
		}
		if name == "PATH" || strings.HasPrefix(name, "GO") || strings.HasPrefix(name, "CGO_") || slices.Contains(load.GoEnvNames, name) {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return out
}

func runKey(o Options, t *targets) cache.Key {
	h := cache.NewHasher("run").String(BinaryID())
	dir, _ := filepath.Abs(o.Dir)
	h.String(dir).Int(int64(len(o.Patterns)))
	for _, p := range o.Patterns {
		h.String(p)
	}
	// An argument that is a file at one run and not at the next, or a file
	// that becomes generated, changes what is reported.
	h.Int(int64(len(t.files)))
	for _, f := range t.files {
		h.String(f.path)
	}
	h.Int(int64(len(t.whole)))
	for _, p := range t.whole {
		h.String(p)
	}
	h.Int(boolInt(o.HonorForeign)).Int(boolInt(o.Compare)).Int(boolInt(o.Baseline)).Int(boolInt(o.Part))
	h.String(o.lookup().Key())
	h.Int(int64(len(o.Rules)))
	for _, id := range o.Rules {
		h.String(id)
	}
	if o.Rules != nil && o.Within != nil {
		// The arguments as given: a file that is never linted narrows the
		// report to nothing, and leaves no pattern or file behind.
		h.Int(int64(len(o.Within.o.Patterns)))
		for _, p := range o.Within.o.Patterns {
			h.String(p)
		}
		h.Int(int64(len(o.Within.t.files)))
		for _, f := range o.Within.t.files {
			h.String(f.path)
		}
	}
	for _, kv := range relevantEnv() {
		h.String(kv)
	}
	return h.Sum()
}

// honoring tells which packages Options.HonorForeign matters to. The others
// share their results with a run that honors no comment of another tool.
type honoring struct {
	o           Options
	enabled     map[string]bool // the linters
	optionsVary bool            // between files
	// factsKey and rootKey are those of scope.keys when none is honored.
	factsKey cache.Key
	rootKey  func(*load.Package) cache.Key
}

func newHonoring(o Options, configs *scope, optionsVary bool) *honoring {
	h := &honoring{o: o, enabled: map[string]bool{}, optionsVary: optionsVary}
	for _, c := range configs.checks {
		h.enabled[c.Linter.Name] = true
	}
	o.HonorForeign = false
	h.factsKey, h.rootKey = configs.keys(o)
	return h
}

func (h *honoring) plainKey(p *load.Package, root bool) cache.Key {
	if root {
		return h.rootKey(p)
	}
	return h.factsKey
}

func (h *honoring) matters(p *load.Package, root bool) bool {
	switch {
	case p.Standard:
		return false
	case !root && !h.enabled["contextcheck"] && !h.enabled["exhaustruct_v5"]:
		return false // no other linter puts what its comments say into facts
	case root && h.enabled["exhaustruct_v5"]:
		return true // the comments of other packages decide its findings
	case h.enabled["gosec"] && (h.optionsVary || !slices.Equal(linters.GosecTags(), []string{suppress.GosecTag})):
		return true // any text can be its comment
	}
	return slices.ContainsFunc(p.Sources, func(name string) bool {
		src, err := h.o.read(name)
		return err != nil || suppress.MayHoldForeign(src)
	})
}

func buildKey(g *load.Graph, tags []string) cache.Key {
	h := cache.NewHasher("build").String(g.Toolchain)
	for _, k := range slices.Sorted(maps.Keys(g.GoEnv)) {
		h.String(k).String(g.GoEnv[k])
	}
	for _, t := range tags {
		h.String(t)
	}
	return h.Sum()
}

// goBuild is a hash of the tags and of what the go command says that it builds
// for, however that was set. Unlike buildKey, it leaves out where things are: GOMOD
// depends on the directory of the run.
func goBuild(g *load.Graph, tags []string) string {
	h := cache.NewHasher("go build")
	for _, k := range []string{"GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOEXPERIMENT", "GOFLAGS", "GOWORK"} {
		h.String(g.GoEnv[k])
	}
	return fmt.Sprintf("%x", h.String(strings.Join(tags, ",")).Sum())
}

func goarchOf(g *load.Graph) string {
	if a := g.GoEnv["GOARCH"]; a != "" {
		return a
	}
	return goarch()
}

func readManifest(store *cache.Store, k cache.Key) *manifest {
	b, ok := store.Get(cache.Run, k)
	if !ok {
		return nil
	}
	var m manifest
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&m) != nil {
		return nil
	}
	return &m
}

// unchanged reports whether every file and directory the run depended on
// is as it was, as far as the manifest can tell.
func (m *manifest) unchanged() bool {
	if m.CgoFailed {
		return false
	}
	// Beside the stamps, since each answer takes a process.
	pkgConfig := make(chan bool, 1)
	go func() { pkgConfig <- load.SamePkgConfig(m.PkgConfig) }()
	return m.unchangedAmong(m.Files, m.Dirs) && m.unchangedAmong(m.RecordFiles, m.RecordDirs) &&
		!slices.ContainsFunc(m.Views, func(v config.View) bool { return !v.Holds() }) && <-pkgConfig
}

func (m *manifest) unchangedAmong(files []fileStamp, dirs []dirStamp) bool {
	for _, st := range files {
		fi, err := os.Stat(st.Path)
		if err != nil {
			if st.holdsWithout(err) {
				continue
			}
			return false
		}
		if !st.holds(fi) {
			return false
		}
		if st.MTime >= m.Written-mtimeSlack {
			b, err := os.ReadFile(st.Path)
			if err != nil || contentHash(b) != st.Hash {
				return false
			}
		}
	}
	for _, d := range dirs {
		fi, err := os.Stat(d.Path)
		if err != nil || fi.ModTime().UnixNano() != d.MTime || modeOf(fi, 0o755) != d.Mode {
			return false
		}
	}
	return true
}

// dependedOn lists the files a run depends on: the sources of packages
// outside the module cache and the standard library, and the module and
// workspace files and configuration, of which some may not exist.
func dependedOn(in *listingInputs, s *scope) (sources, others []string) {
	g := in.g
	modcache := g.GoEnv["GOMODCACHE"]
	for _, p := range g.Packages {
		if immutable(p, modcache) {
			continue
		}
		// go lists none or part of the files of a package that it cannot read.
		// Recorded as missing, what it may not open is looked at again.
		if p.Dir != "" && len(p.Errors) > 0 {
			for _, u := range load.Unread(g, in.tags, p.Dir) {
				if u.Denied() {
					others = append(others, u.Path)
				}
			}
		}
		for _, l := range [][]string{p.Sources, p.OtherFiles, p.Ignored, p.Embed} {
			sources = append(sources, l...)
		}
	}
	for _, c := range s.configs {
		others = append(others, configFiles(c)...)
	}
	others = slices.Concat(others, in.Files, s.comparedFiles, s.aside.configs, s.aside.files, s.premiseFiles)
	slices.Sort(others)
	others = slices.Compact(others)
	if env := g.GoEnv["GOENV"]; env != "" && env != "off" {
		others = append(others, env)
	}
	return sources, others
}

// record fills the manifest with what the run depended on and the
// directories stampDirs found.
func (m *manifest) record(in *listingInputs, ft *files, s *scope, dirs stampedDirs) {
	sources, others := dependedOn(in, s)
	notRead := map[string]bool{}
	for _, name := range slices.Concat(sources, dirs.invalid) {
		if _, ok := ft.hash(name); !ok {
			notRead[name] = true
		}
	}
	absent := map[string]bool{}
	for _, name := range slices.Concat(others, dirs.leftOut) {
		if _, ok := ft.hash(name); !ok {
			absent[name] = true
		}
	}
	for _, name := range slices.Concat(in.Absent, dirs.absent, s.absent()) {
		absent[name] = true
	}
	m.Dirs = dirs.stamps
	for name := range absent {
		fi, err := os.Lstat(name)
		switch {
		case err != nil && dirs.shows(name):
		case err == nil && fi.IsDir(): // go takes no directory for a go.mod or go.work
			m.Dirs = append(m.Dirs, newDirStamp(name, fi))
		default:
			m.Files = append(m.Files, fileStamp{Path: name, Size: noFile})
		}
	}
	for name := range notRead {
		m.Files = append(m.Files, fileStamp{Path: name, Size: unreadFile})
	}
	m.Files = append(m.Files, ft.stamps()...)
	m.headers = ft.headers()
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	m.dirNames = dirs.names
	m.Views = s.views()
}

// mainModules lists the paths of the main modules, sorted.
func mainModules(g *load.Graph) []string {
	paths := map[string]bool{}
	for _, p := range g.Packages {
		if p.Module != nil && p.Module.Main {
			paths[p.Module.Path] = true
		}
	}
	return slices.Sorted(maps.Keys(paths))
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

func boolInt(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// procs returns n, or GOMAXPROCS when n is not positive.
func procs(n int) int {
	if n > 0 {
		return n
	}
	return runtime.GOMAXPROCS(0)
}

// SlowAfter is how long an analyzer runs on one package before the run says
// so: far longer than one takes unless something is wrong. Only tests change it.
var SlowAfter = 10 * time.Second

// slowWarning names on w the rule of the run whose analyzer is slow on a
// package, or the analyzer itself when it only serves rules.
func slowWarning(w io.Writer, checks []*linters.Check) func(*analysis.Analyzer, *load.Package) {
	if w == nil {
		return nil
	}
	return func(a *analysis.Analyzer, p *load.Package) {
		name := a.Name
		if of := rulesOf(checks, a); len(of) > 0 {
			name = of[0].ID()
		}
		fmt.Fprintf(w, "golyze: %s has been running on %s for %s\n", name, p.ID, SlowAfter)
	}
}
