package engine

import (
	"cmp"
	"fmt"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/memory"
	"github.com/golyze/golyze/internal/report"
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
	var inPath programs
	if manifests {
		inPath.Go = findGo()
	}
	PrepareHeap()
	l := &listing{o: o, logf: logf, lookup: lookup, ed: ed, store: store, targets: t}
	defer l.stop()
	if err := l.list(prev); err != nil {
		return nil, err
	}
	if manifests {
		inPath.listed(o.Dir, l.graph.GoEnv)
	}
	skippedUnread, err := l.narrow()
	if err != nil {
		return nil, err
	}
	g, lopts, builds := l.graph, l.opts, l.buildOf()
	// The walk goes beside the checks, not after them. A comparison runs on
	// wider patterns than the run was given. A run without a change takes the
	// answer of the run before, which stamped every directory and go.mod that this reads.
	var notLinted chan report.NotLinted
	if !o.Part && !o.Compare {
		notLinted = make(chan report.NotLinted, 1)
		mains := slices.Sorted(maps.Keys(rootModuleDirs(g.Roots)))
		go func(o Options) { notLinted <- t.unlintedDirs(builds, o, mains) }(o) // o.checkout is set below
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
	if l.lostHeaders {
		ft = newFiles(nil) // reads every file again, for its header
	}
	ft.prevHeaders = l.prevHeaders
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
	if !slices.ContainsFunc(configs.checks, isGoRule) { // one can read other files of its checkout
		o.checkout = checkoutOf(o)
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

	std, err := readStandardLibrary(g, lopts.Tags, analyzers, logf)
	if err != nil {
		return nil, err
	}
	res := &Result{Kept: Kept{NotNeeded: notNeeded, ModuleConfigs: compared}, LeftOut: leftOutEdits}
	c := &computation{
		o: o, logf: logf, far: far, g: g, fset: l.fset, pre: l.pre, build: buildKey(g, lopts.Tags, o.checkout), sizes: types.SizesFor("gc", goarchOf(g)),
		ft: ft, store: store, ed: ed, placed: placed, configs: configs, linted: own.roots, analyzers: analyzers, std: std, res: res,
	}
	c.prepare()
	c.lookUp()
	pkgConfig, answered := g.PkgConfigs()
	if !answered {
		// Entries can hold for all that import a package for which pkg-config
		// fails, and no wave would wait for the error.
		if err := g.WaitCgo(); err != nil {
			return nil, err
		}
	}
	skipUnreferenced(g, own.roots, c.order, c.state)

	if o.Timing {
		res.Times = &Times{timed: map[string]bool{}, all: map[string]bool{}}
		for _, p := range g.Roots {
			res.Times.all[timePackage(p)] = true
		}
		res.Times.checks, c.timer = checks, &res.Times.timer
	} else if far != nil {
		res.Times = &Times{checks: checks}
		res.Times.timer.From = t0.Add(LongAfter / 2)
	}
	if res.Times != nil {
		res.Times.loaded = time.Since(t0)
		defer func() { res.Times.took = time.Since(t0) }()
	}
	// Deferred, because a run that fails must not write to the cache after it
	// returned either.
	defer c.writes.Wait()
	if err := c.run(); err != nil {
		return nil, err
	}
	if err := <-leftOut; err != nil {
		return nil, err
	}
	d, err := configs.decideAll(c.order, own.roots, c.state)
	if err != nil {
		return nil, err
	}
	manifests = manifests && !full.aside.unread
	r := &results{listing: l, g: g, full: full, configs: configs, linted: own.roots, others: elsewhere, c: c, d: d, inputs: inputs, res: res}
	if err := r.gather(); err != nil {
		return nil, err
	}
	r.addComments()
	r.keepFixes(files)
	if r.records, err = readBaselines(); err != nil {
		return nil, err
	}
	r.hide()
	if err := r.describe(); err != nil {
		return nil, err
	}
	if notLinted != nil {
		res.NotLinted = <-notLinted
	}
	if o.Compare {
		if err := r.compared(); err != nil {
			return nil, err
		}
	} else {
		r.finish()
	}
	res.Safe = countSafe(res.Issues)
	logf("reported %d issues after %d waves", len(res.Issues), c.waves)
	logf("%s", memory.State())
	if manifests {
		m := &manifest{Written: time.Now().UnixNano(), Kept: res.Kept, Tests: lopts.Tests, CgoFailed: r.cgoFailed || !answered, PkgConfig: pkgConfig, Programs: inPath, SkippedUnread: skippedUnread}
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
		if m := g.NotDownloaded(inputs().ModuleInputs); m != "" {
			logf("not kept for the next run: %s is not in the module cache", m)
			return res, nil
		}
		r.records.stamp(m)
		if o.Absent != nil {
			m.stampRecordFiles(o.Absent.Read())
		}
		m.Listing = l.key
		c.writes.Go(func() { m.put(store, runKey, g) })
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
