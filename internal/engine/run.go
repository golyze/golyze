package engine

import (
	"bytes"
	"encoding/gob"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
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

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/check"
	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/driver"
	"github.com/wadackel/golyze/internal/linters"
	"github.com/wadackel/golyze/internal/load"
	"github.com/wadackel/golyze/internal/pattern"
	"github.com/wadackel/golyze/internal/report"
	"github.com/wadackel/golyze/internal/stdfacts"
)

// manifest is what a no-change rerun compares and returns: every file and
// directory the previous run depended on, and its result.
type manifest struct {
	Written int64
	// Listing is the cache key of the go list output the run used.
	Listing cache.Key
	// Headers is the cache key of the constraint headers of the files, or
	// zero when no file has one. Kept apart from Files, which a run with
	// no change decodes: a field more in each stamp cost such runs 2 to 4%.
	Headers cache.Key
	headers []headerStamp
	// DirNames is the cache key of the names in each directory of Dirs,
	// apart from Dirs for the same reason as Headers.
	DirNames cache.Key
	dirNames []nameStamp
	Files    []fileStamp
	Dirs     []dirStamp
	Issues   []report.Issue
	Errors   []string
}

type dirStamp struct {
	Path  string
	MTime int64
}

// Run lints.
func Run(o Options) (*Result, error) {
	t0 := time.Now()
	logf := func(format string, args ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, "golyze: %6.0fms "+format+"\n", append([]any{float64(time.Since(t0).Microseconds()) / 1000}, args...)...)
		}
	}
	checks, err := Checks(o.Config)
	if err != nil {
		return nil, err
	}
	analyzers := make([]*analysis.Analyzer, 0, len(checks))
	for _, c := range checks {
		analyzers = append(analyzers, c.Analyzer)
	}

	var store *cache.Store
	if o.CacheDir != "" {
		if store, err = cache.Open(o.CacheDir); err != nil {
			logf("cache off: %v", err)
			store = nil
		}
	}
	runKey := runKey(o)
	var prev *manifest
	if store != nil {
		prev = readManifest(store, runKey)
		if prev != nil && prev.unchanged() {
			logf("no change since the last run")
			res := &Result{Issues: prev.Issues}
			for _, e := range prev.Errors {
				res.Errors = append(res.Errors, errors.New(e))
			}
			return res, nil
		}
	}
	PrepareHeap()

	lopts := load.Options{Dir: o.Dir, Patterns: o.Patterns, Tests: !o.Config.Ignored(filepath.Join(o.Config.Dir, "x_test.go")), Tags: o.Config.Tags, AsyncCgo: true}
	if store != nil {
		lopts.CgoDir = filepath.Join(o.CacheDir, "cgo")
		// After a run of the same configuration, the cgo cache most likely
		// holds the files already (an edit of go-sqlite3's plain Go files
		// paid 6% wall time and 50% CPU time for the early listing).
		lopts.EarlyCgo = prev == nil
	}
	var prevHeaders map[string]cache.Key
	if prev != nil {
		prevHeaders = readHeaders(store, prev.Headers)
	}
	var g *load.Graph
	var listing cache.Key
	if prev != nil && prev.Listing != (cache.Key{}) {
		// A content-only edit leaves go list's answer as it was, and go
		// list is most of an edit run's time on large modules.
		edited, ok := prev.editedFiles(func() map[string]cache.Key { return readDirNames(store, prev.DirNames) })
		b, stored := store.Get("listing", prev.Listing)
		switch {
		case !ok:
			logf("listing: more than Go file contents changed")
		case !stored:
			logf("listing: not in the cache")
		default:
			if rg, err := load.Reload(b, lopts); err != nil {
				logf("listing: %v", err)
			} else if sameListing(rg, edited, prevHeaders) {
				g, listing = rg, prev.Listing
				logf("reused the package listing (%d edited files)", len(edited))
			} else {
				logf("listing: an edit changes imports, names or constraints")
			}
		}
	}
	fset := token.NewFileSet()
	var pre *check.Preparse
	if g == nil {
		// The cores are mostly idle while go list runs. Half of them gave
		// the same wall time as all, for less CPU time. After a run, most
		// packages are cached and the parses would be wasted (lo's edit of
		// a file with constraints: 31% more CPU time).
		if ctxt, ok := load.BuildContext(lopts); ok && prev == nil {
			pre = check.StartPreparse(fset, ctxt, max(1, procs(o.Procs)/2), func(fn func(string, []fs.DirEntry)) { load.PatternDirs(lopts, fn) })
		}
		g, err = load.Load(lopts)
		pre.Stop()
		if err != nil {
			return nil, err
		}
		logf("listed %d packages, %d roots", len(g.Packages), len(g.Roots))
	}
	// At the end of the run the walk (30 to 60ms on large modules) delayed
	// the exit. Stamped before the analysis, a file added during the run,
	// which the listing lacks, also makes the next run list again.
	dirStamps := make(chan stampedDirs, 1)
	if store != nil {
		go func() { dirStamps <- stampDirs(g, o.Config.RuleDirs) }()
	}

	ft := newFiles(prev)
	ft.prevHeaders = prevHeaders
	factAnalyzers := driver.FactAnalyzers(analyzers)
	needFacts := len(factAnalyzers) > 0
	var stdTypes *stdfacts.Types
	if os.Getenv("GOLYZE_STDFACTS") != "off" {
		key := stdfacts.Key(g.Toolchain, g.GoEnv, o.Config.Tags)
		if stdTypes, err = stdfacts.LoadTypes(key); err != nil {
			return nil, err
		}
		logf("standard library types %q: %v", key, stdTypes != nil)
		if stdTypes != nil {
			linters.SetStdExport(stdTypes.Package)
		}
	}
	var bundle *stdfacts.Bundle
	if needFacts && os.Getenv("GOLYZE_STDFACTS") != "off" {
		// The bundle holds the facts of every analyzer golyze has, so gob
		// must know all their types, not only those of this run.
		var every []*analysis.Analyzer
		for _, l := range linters.All() {
			for _, c := range l.Checks {
				every = append(every, c.Analyzer)
			}
		}
		driver.RegisterFacts(every)
		key := stdfacts.Key(g.Toolchain, g.GoEnv, o.Config.Tags)
		if bundle, err = stdfacts.Load(key, factAnalyzers); err != nil {
			return nil, err
		}
		logf("standard library facts %q: %v", key, bundle != nil)
	}

	// Decide which packages need computing. A package is computed when it
	// has no entry; one with an entry waits for its dependencies, and its
	// entry is used if they kept their API and facts.
	cfgKey := configKey(o)
	buildKey := buildKey(g, o.Config.Tags)
	roots := map[*load.Package]bool{}
	for _, r := range g.Roots {
		roots[r] = true
	}
	order := needed(g)
	state := make(map[*load.Package]*pkgState, len(order))
	var lookups sync.WaitGroup
	var mu sync.Mutex
	sem := make(chan struct{}, lookupLimit)
	for _, p := range order {
		st := &pkgState{}
		state[p] = st
		if p.Standard && bundle != nil {
			if facts, ok := bundle.Packages[p.PkgPath]; ok && p.ForTest == "" {
				// The bundle is fixed per toolchain, so its key stands for
				// both the API and the facts.
				st.decided = true
				st.facts = facts
				st.api = cache.NewHasher("stdapi").String(bundle.Key).String(p.ID).Sum()
				st.digest = st.api
				continue
			}
		}
		lookups.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			src, ok := sourceHash(p, g, ft)
			k := cache.NewHasher("pkg").Key(cfgKey).Key(buildKey).Key(src).String(p.ID).Int(boolInt(roots[p])).Sum()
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
	logf("looked up %d packages", len(order))
	skipUnreferenced(g, order, state)

	sizes := types.SizesFor("gc", goarchOf(g))
	res := &Result{}
	var all []report.Issue
	var writes sync.WaitGroup
	// A thousand writes at once into the cache's few directories took
	// longer than the same writes a few at a time (APFS serializes changes
	// to a directory).
	writeSem := make(chan struct{}, 8)
	enabledLinters := map[string]bool{}
	for _, id := range o.Config.Enabled() {
		if chk, err := linters.Lookup(id); err == nil {
			enabledLinters[chk.Linter.Name] = true
		}
	}
	proc := &report.Processor{Generated: report.GeneratedStrict, Nolint: true, UniqByLine: true, Fset: fset, Aliases: aliases(),
		Enabled: func(linter string) bool { return enabledLinters[linter] }}
	byPath := map[*load.Package]map[string]*load.Package{}
	std := map[string]bool{}
	for _, p := range order {
		if p.Standard {
			std[p.PkgPath] = true
		}
	}
	hasCachedImporter := map[*load.Package]bool{}
	for _, p := range order {
		if state[p].entry != nil {
			for _, d := range deps(p) {
				hasCachedImporter[d] = true
			}
		}
	}
	frozen := frozenAPIs(order, state, g.GoEnv["GOMODCACHE"])
	objects := newObjectHasher(func(p *types.Package) bool { return std[p.Path()] })
	objects.fixed = map[string]cache.Key{}
	for p, k := range frozen {
		if !p.Standard {
			objects.fixed[p.PkgPath] = k
		}
	}
	// refsOf groups what a package computed in this run refers to by
	// dependency, or returns nil when it refers to a package it cannot
	// place. The hashes are left to fill, off the wave's lock.
	type pendingRefs struct {
		rs   *refSet
		objs [][]types.Object
	}
	refsOf := func(p *load.Package) *pendingRefs {
		st := state[p]
		if !st.checked {
			return nil
		}
		idx := byPath[p]
		if idx == nil {
			idx = pkgsByPath(p)
			byPath[p] = idx
		}
		pr := &pendingRefs{rs: &refSet{}}
		for _, path := range st.dot {
			d := idx[path]
			if d == nil {
				return nil
			}
			pr.rs.Dot = append(pr.rs.Dot, d.ID)
		}
		byDep := map[string][]types.Object{}
		depAPI := map[string]cache.Key{}
		for _, obj := range st.used {
			path := obj.Pkg().Path()
			if path == "unsafe" || path == "C" { // no package to list, and fixed
				continue
			}
			d := idx[path]
			if d == nil {
				return nil
			}
			if !d.Standard {
				byDep[d.ID] = append(byDep[d.ID], obj)
				depAPI[d.ID] = state[d].api
			}
		}
		for _, id := range slices.Sorted(maps.Keys(byDep)) {
			objs := byDep[id]
			sort.Slice(objs, func(i, j int) bool { return objs[i].Name() < objs[j].Name() })
			names := make([]string, len(objs))
			for i, o := range objs {
				names[i] = o.Name()
			}
			pr.rs.Deps = append(pr.rs.Deps, depObjects{Pkg: id, API: depAPI[id], Names: names})
			pr.objs = append(pr.objs, objs)
		}
		return pr
	}
	fillRefs := func(pr *pendingRefs) []byte {
		for i, objs := range pr.objs {
			h := cache.NewHasher("objects")
			for _, o := range objs {
				h.String(o.Name()).Key(objects.hash(o))
			}
			pr.rs.Deps[i].Hash = h.Sum()
		}
		return encodeRefs(pr.rs)
	}
	// validThroughRefs reports whether p's entry still holds although the
	// API of some dependencies changed: their facts are the same, none is
	// imported with a dot, and the objects p refers to in them hash as
	// they did. Such a dependency was computed in this run, so its types
	// are at hand.
	validThroughRefs := func(p *load.Package) bool {
		st := state[p]
		e := st.entry
		if e == nil || len(e.Refs) == 0 {
			return false
		}
		now := depRefs(p, state)
		if len(now) != len(e.Deps) {
			return false
		}
		changed := map[string]bool{}
		for i := range now {
			if now[i].ID != e.Deps[i].ID || now[i].FactsDigest != e.Deps[i].FactsDigest {
				return false
			}
			if now[i].API != e.Deps[i].API {
				changed[now[i].ID] = true
			}
		}
		rs := decodeRefs(e.Refs)
		if rs == nil {
			return false
		}
		for _, id := range rs.Dot {
			if changed[id] {
				return false
			}
		}
		byID := map[string]*load.Package{}
		for _, d := range st.depList(p) {
			byID[d.ID] = d
		}
		for _, r := range rs.Deps {
			if !changed[r.Pkg] {
				continue
			}
			d := byID[r.Pkg]
			if d == nil {
				return false
			}
			if state[d].api == r.API {
				continue
			}
			if state[d].types == nil {
				return false
			}
			if k, ok := objects.hashObjects(state[d].types.Scope(), r.Names); !ok || k != r.Hash {
				if os.Getenv("GOLYZE_DEBUG_CACHE") != "" {
					logf("refs %s: objects of %s changed", p.ID, r.Pkg)
				}
				return false
			}
		}
		// The objects are as recorded under each dependency's API now.
		for i := range rs.Deps {
			if d := byID[rs.Deps[i].Pkg]; d != nil {
				rs.Deps[i].API = state[d].api
			}
		}
		st.refs = encodeRefs(rs)
		st.rewrite = true
		return true
	}
	// needsTypes reports a package to compute although its entry holds: an
	// importer's entry holds only if the objects it refers to in it are
	// as recorded, and they were recorded under another API than the
	// entry's, so only its types can tell. One package checked again
	// costs less than its importers.
	importers := map[*load.Package][]*load.Package{}
	for _, p := range order {
		for _, d := range deps(p) {
			importers[d] = append(importers[d], p)
		}
	}
	needsTypes := func(p *load.Package) bool {
		api := state[p].entry.API
		for _, i := range importers[p] {
			ie := state[i].entry
			if ie == nil || state[i].decided || len(ie.Refs) == 0 {
				continue
			}
			for _, d := range ie.Deps {
				if d.ID != p.ID || d.API == api {
					continue
				}
				if rs := decodeRefs(ie.Refs); rs != nil {
					for _, r := range rs.Deps {
						if r.Pkg == p.ID && r.API != api {
							return true
						}
					}
				}
			}
		}
		return false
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
			cached := ready && (valid(st.entry, depRefs(p, state)) || validThroughRefs(p))
			if cached && needsTypes(p) {
				cached, st.forced = false, true
			}
			switch {
			case cached:
				st.decided = true
				st.api, st.digest, st.facts, st.issues = st.entry.API, st.entry.FactsDigest, st.entry.Facts, st.entry.Issues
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
		for i := len(order) - 1; i >= 0; i-- {
			p := order[i]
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
			if k, ok := frozen[p]; ok {
				st.api = k
			} else if f.Unit.Types != nil {
				st.checked = true
				own, foreign := apiHash(f.Unit.Types, objects)
				st.api = deepAPI(own, foreign, objects)
				// An importer with an entry compares what it refers to
				// only in a dependency whose API changed.
				if hasCachedImporter[p] && (st.entry == nil || st.entry.API != st.api || st.forced) {
					st.types = f.Unit.Types
				}
				st.used, st.dot = f.Unit.Refers, f.Unit.DotImports
			}
			st.facts, st.digest = f.Facts, f.FactsDigest
		}
		w.filter = func(p *load.Package, f driver.Finished) {
			st := state[p]
			fileMap := map[string]*ast.File{}
			for _, file := range f.Unit.Files {
				fileMap[fset.PositionFor(file.Package, false).Filename] = file
			}
			proc.Files = fileMap
			st.issues = proc.Filter(unitIssues(o, f.Unit, fset, f.Diagnostics))
		}
		w.settle = func(p *load.Package, f driver.Finished) {
			st := state[p]
			if store == nil || !f.Clean || f.Unit.Types == nil || st.key == (cache.Key{}) {
				return
			}
			if roots[p] {
				for _, is := range st.issues {
					if !slices.Contains(p.Sources, is.Pos.Filename) {
						return
					}
				}
			}
			e := &pkgEntry{Deps: depRefs(p, state), API: st.api, FactsDigest: st.digest, Facts: st.facts, Issues: st.issues}
			pr := refsOf(p)
			key := st.key
			writes.Go(func() {
				writeSem <- struct{}{}
				if pr != nil {
					e.Refs = fillRefs(pr)
				}
				writeEntry(store, key, e)
				<-writeSem
			})
		}
		dr := driver.Run(g, driver.Options{
			Fset: fset, Preparse: pre, Sizes: sizes, Procs: o.Procs, Analyzers: analyzers, Timing: o.Timing, Labels: o.Labels,
			Roots: wroots, Compute: compute, Maybe: maybe, Finished: w.done, Prune: true,
			Refers: func(p *load.Package) bool {
				_, ok := frozen[p]
				return !ok
			},
			// The processor drops every diagnostic in these files.
			Skip: ast.IsGenerated, Local: linters.Local(), Views: linters.Views(),
			StdTypes: func(p *load.Package) []byte {
				if stdTypes == nil || p.ForTest != "" {
					return nil
				}
				return stdTypes.Package(p.PkgPath)
			},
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
		skipped := 0
		for _, p := range misses {
			if state[p].skipped {
				skipped++
			}
		}
		logf("wave %d: computed %d packages (%d linted, %d skipped), checks done at %dms", waves, len(misses)-skipped, len(wroots), skipped, dr.CheckDone.Milliseconds())
		if o.Timing {
			logTiming(o, dr)
		}
		res.Errors = append(res.Errors, dr.Errors...)
		for _, p := range misses {
			state[p].decided = true
		}
	}
	for _, p := range order {
		if roots[p] {
			all = append(all, state[p].issues...)
		}
	}
	res.Issues = proc.Finish(all)
	logf("reported %d issues after %d waves", len(res.Issues), waves)
	if store != nil {
		m := &manifest{Written: time.Now().UnixNano(), Issues: res.Issues}
		for _, e := range res.Errors {
			m.Errors = append(m.Errors, e.Error())
		}
		m.record(g, ft, o, <-dirStamps)
		m.Listing = listing
		writes.Go(func() {
			if m.Listing == (cache.Key{}) {
				if b, err := g.Listing(lopts.Tests); err == nil {
					k := cache.NewHasher("listing").Bytes(b).Sum()
					if store.Put("listing", k, b) == nil {
						m.Listing = k
					}
				}
			}
			if len(m.headers) > 0 {
				var buf bytes.Buffer
				if gob.NewEncoder(&buf).Encode(m.headers) == nil {
					k := cache.NewHasher("headers").Bytes(buf.Bytes()).Sum()
					if store.Put("headers", k, buf.Bytes()) == nil {
						m.Headers = k
					}
				}
			}
			if len(m.dirNames) > 0 {
				var buf bytes.Buffer
				if gob.NewEncoder(&buf).Encode(m.dirNames) == nil {
					k := cache.NewHasher("dirnames").Bytes(buf.Bytes()).Sum()
					if store.Put("dirnames", k, buf.Bytes()) == nil {
						m.DirNames = k
					}
				}
			}
			var buf bytes.Buffer
			if gob.NewEncoder(&buf).Encode(m) == nil {
				_ = store.Put("run", runKey, buf.Bytes())
			}
		})
	}
	writes.Wait()
	return res, nil
}

// unitIssues turns one linted package's errors and diagnostics into issues
// at their configured levels.
func unitIssues(o Options, u *check.Unit, fset *token.FileSet, diags []driver.Diagnostic) []report.Issue {
	var issues []report.Issue
	unadjust := unadjuster(u, fset)
	for _, e := range u.ParseErrors {
		issues = append(issues, report.Issue{Rule: "golyze/syntax", Linter: "typecheck", Level: "error", Text: e.Error(), Pos: errPos(e)})
	}
	for _, e := range u.TypeErrors {
		issues = append(issues, report.Issue{Rule: "golyze/typecheck", Linter: "typecheck", Level: "error", Text: e.Msg, Pos: unadjust(e.Fset.Position(e.Pos))})
	}
	for _, d := range diags {
		chk := linters.ForAnalyzer(d.Analyzer)
		if chk == nil {
			continue
		}
		pos := diagPosition(fset, d.Pos, chk.Linter.PhysicalPos, unadjust)
		lvl := o.Config.LevelFor(chk.ID(), pos.Filename)
		if lvl == config.Off {
			continue
		}
		order := [3]int{chk.Rank(), d.Seq, 0}
		is := report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(), Text: chk.Text(d.Message), Hint: chk.Hint, Pos: pos, Order: order}
		if linter, ok := strings.CutPrefix(d.Category, linters.NolintExpectPrefix); ok {
			is.ExpectNoLint, is.ExpectedLinter = true, linter
		}
		issues = append(issues, is)
		// Related information becomes issues of its own, as golangci-lint
		// prints it, so suppressions and the baseline can address it.
		for i, rel := range d.Related {
			rpos := unadjust(fset.Position(rel.Pos))
			if rpos.Filename != pos.Filename {
				rpos = pos
			}
			issues = append(issues, report.Issue{Rule: chk.ID(), Linter: chk.Linter.Name, Level: lvl.String(),
				Text: d.Analyzer.Name + "(related information): " + rel.Message, Pos: rpos, Order: [3]int{order[0], order[1], i + 1}})
		}
	}
	kept := issues[:0]
	for _, is := range issues {
		if !o.Config.Ignored(is.Pos.Filename) {
			kept = append(kept, is)
		}
	}
	return kept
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

func logTiming(o Options, dr *driver.Result) {
	for _, kind := range []string{"root", "dep", "std"} {
		fmt.Fprintf(o.Log, "golyze:   %-5s parse %7.1fms  check %7.1fms  analyze %7.1fms\n", kind,
			ms(dr.Spent[[2]string{kind, "parse"}]), ms(dr.Spent[[2]string{kind, "check"}]), ms(dr.Spent[[2]string{kind, "analyze"}]))
	}
	type at struct {
		name string
		d    time.Duration
	}
	var ts []at
	for a, d := range dr.Time {
		ts = append(ts, at{a.Name, d})
	}
	sort.Slice(ts, func(i, j int) bool { return ts[i].d > ts[j].d })
	for i, t := range ts {
		if i == 15 {
			break
		}
		fmt.Fprintf(o.Log, "golyze:   %-24s %8.1fms\n", t.name, ms(t.d))
	}
	// Per linter, for choosing what to port: analyzers that belong to no
	// check (inspect, buildssa, shared runs) are listed by name.
	byLinter := map[string]time.Duration{}
	for a, d := range dr.Time {
		name := "shared:" + a.Name
		if c := linters.ForAnalyzer(a); c != nil {
			name = c.Linter.Name
		}
		byLinter[name] += d
	}
	for _, name := range slices.Sorted(maps.Keys(byLinter)) {
		fmt.Fprintf(o.Log, "golyze:   linter %-28s %8.1fms\n", name, ms(byLinter[name]))
	}
}

// binaryID identifies the running golyze build, since rules change with it.
func binaryID() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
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
		if strings.HasPrefix(kv, "GO") || strings.HasPrefix(kv, "CGO_") || strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	slices.Sort(out)
	return out
}

func runKey(o Options) cache.Key {
	h := cache.NewHasher("run").String(binaryID())
	dir, _ := filepath.Abs(o.Dir)
	h.String(dir).Int(int64(len(o.Patterns)))
	for _, p := range o.Patterns {
		h.String(p)
	}
	h.String(o.Config.Path)
	for _, kv := range relevantEnv() {
		h.String(kv)
	}
	return h.Sum()
}

// configKey covers what decides the issues of a package besides its
// sources: the golyze build and the configuration.
func configKey(o Options) cache.Key {
	h := cache.NewHasher("config").String(binaryID()).String(o.Config.Path)
	for _, f := range configFiles(o.Config) {
		b, _ := os.ReadFile(f)
		h.String(f).Bytes(b)
	}
	return h.Sum()
}

// configFiles lists the files that make up the configuration: golyze.yaml,
// the files it extends, and the visible rule files.
func configFiles(c *config.Config) []string {
	return append(slices.Clone(c.Files), pattern.Files(c.RuleDirs)...)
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

func goarchOf(g *load.Graph) string {
	if a := g.GoEnv["GOARCH"]; a != "" {
		return a
	}
	return goarch()
}

func readManifest(store *cache.Store, k cache.Key) *manifest {
	b, ok := store.Get("run", k)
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
// is as it was.
func (m *manifest) unchanged() bool {
	for _, st := range m.Files {
		fi, err := os.Stat(st.Path)
		if err != nil {
			if st.Size == -1 && errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return false
		}
		if fi.Size() != st.Size || fi.ModTime().UnixNano() != st.MTime {
			return false
		}
		if st.MTime >= m.Written-mtimeSlack {
			b, err := os.ReadFile(st.Path)
			if err != nil || cache.NewHasher("file").Bytes(b).Sum() != st.Hash {
				return false
			}
		}
	}
	for _, d := range m.Dirs {
		fi, err := os.Stat(d.Path)
		if err != nil || fi.ModTime().UnixNano() != d.MTime {
			return false
		}
	}
	return true
}

// record fills the manifest with what the run depended on: the sources of
// packages outside the module cache and the standard library, module and
// workspace files, configuration, and the directories stampDirs found.
func (m *manifest) record(g *load.Graph, ft *files, o Options, dirs stampedDirs) {
	modcache := g.GoEnv["GOMODCACHE"]
	for _, p := range g.Packages {
		if immutable(p, modcache) {
			continue
		}
		for _, l := range [][]string{p.Sources, p.OtherFiles, p.Ignored, p.Embed} {
			for _, name := range l {
				ft.hash(name)
			}
		}
	}
	extra := configFiles(o.Config)
	if env := g.GoEnv["GOENV"]; env != "" && env != "off" {
		extra = append(extra, env)
	}
	for dir := range mainModuleDirs(g) {
		for _, name := range []string{"go.mod", "go.sum", "go.work", "go.work.sum", filepath.Join("vendor", "modules.txt")} {
			extra = append(extra, filepath.Join(dir, name))
		}
	}
	for _, name := range extra {
		if _, ok := ft.hash(name); !ok {
			m.Files = append(m.Files, fileStamp{Path: name, Size: -1})
		}
	}
	m.Files = append(m.Files, ft.stamps()...)
	m.headers = ft.headers()
	sort.Slice(m.Files, func(i, j int) bool { return m.Files[i].Path < m.Files[j].Path })
	m.Dirs = dirs.stamps
	m.dirNames = dirs.names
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

// stampDirs records the rule directories and every directory of the main
// modules, whose modification times change when files are added or
// removed.
// stampedDirs is what stampDirs found: each directory's modification time,
// and the names in the module's directories.
type stampedDirs struct {
	stamps []dirStamp
	names  []nameStamp
}

func stampDirs(g *load.Graph, ruleDirs []string) stampedDirs {
	var out stampedDirs
	// Rule directories start with a dot, so the walk below skips them.
	for _, dir := range ruleDirs {
		if fi, err := os.Stat(dir); err == nil {
			out.stamps = append(out.stamps, dirStamp{dir, fi.ModTime().UnixNano()})
		}
	}
	var walk func(path string, top bool)
	walk = func(path string, top bool) {
		fi, err := os.Lstat(path)
		if err != nil || !fi.IsDir() && !top {
			return
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return
		}
		out.stamps = append(out.stamps, dirStamp{path, fi.ModTime().UnixNano()})
		out.names = append(out.names, nameStamp{path, dirNamesKey(entries)})
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && name != "testdata" {
				walk(filepath.Join(path, name), false)
			}
		}
	}
	for dir := range mainModuleDirs(g) {
		walk(dir, true)
	}
	return out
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
