package engine

import (
	"go/token"
	"io/fs"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/load"
)

// listing lists the packages of a run: what the go command has of them, for the
// build tags that their configurations ask for.
type listing struct {
	o       Options
	logf    func(string, ...any)
	lookup  *config.Lookup
	ed      *edited
	store   *cache.Store // or nil
	targets *targets

	build builds
	opts  load.Options
	graph *load.Graph
	// key is that of the listing in the cache when graph is from there.
	key  cache.Key
	fset *token.FileSet
	pre  *check.Preparse

	// prevHeaders are those of the run before. lostHeaders: they were removed from the
	// cache since then.
	prevHeaders map[string]listingText
	lostHeaders bool

	listed []*load.Graph // all, for stop
}

// stop ends what cgo still does for a listing.
func (l *listing) stop() {
	for _, g := range l.listed {
		g.StopCgo()
	}
}

// list sets the graph. prev is the run before, or nil.
func (l *listing) list(prev *manifest) error {
	l.fset = token.NewFileSet()
	l.build = guessBuilds(l.o.Dir, l.lookup, l.targets, prev)
	l.opts = load.Options{Dir: l.o.Dir, Patterns: l.targets.patterns, Tests: l.build.tests, Tags: l.build.tags, AsyncCgo: true, Edited: l.ed.files, TempDir: l.ed.root}
	if err := l.targets.refusedSets(l.opts); err != nil {
		return err
	}
	if l.store != nil {
		l.opts.CgoDir = cache.Cgo.In(l.o.CacheDir)
		// After a run of the same configuration, the cgo cache most likely
		// holds the files already (an edit of go-sqlite3's plain Go files
		// paid 6% wall time and 50% CPU time for the early listing).
		l.opts.EarlyCgo = prev == nil && l.ed.none() // it lists the files on disk
	}
	if prev != nil {
		l.reuse(prev)
	}
	if l.graph != nil {
		return nil
	}
	return l.load(prev == nil)
}

// reuse takes the listing of the run before from the cache if it still holds.
func (l *listing) reuse(prev *manifest) {
	l.prevHeaders = readHeaders(l.store, prev.Headers)
	l.lostHeaders = l.prevHeaders == nil && prev.Headers != (cache.Key{})
	if prev.Listing == (cache.Key{}) {
		return
	}
	// A content-only edit leaves go list's answer as it was, and go
	// list is most of an edit run's time on large modules.
	edited, ok := prev.editedFiles(func() map[string]cache.Key { return readDirNames(l.store, prev.DirNames) })
	edited = l.ed.add(edited)
	b, stored := l.store.Get(cache.Listing, prev.Listing)
	switch {
	case !ok:
		l.logf("listing: more than Go file contents changed")
	case !stored || l.lostHeaders:
		l.logf("listing: not in the cache")
	default:
		rg, err := load.Reload(b, l.opts)
		if err != nil {
			l.logf("listing: %v", err)
			break
		}
		l.listed = append(l.listed, rg)
		if dir := rg.Gone(); dir != "" {
			l.logf("listing: %s is gone", dir)
			break
		}
		if sameListing(rg, edited, l.prevHeaders, l.ed.files, l.opts.Tags) {
			l.graph, l.key = rg, prev.Listing
			l.logf("reused the package listing (%d edited files)", len(edited))
		} else {
			l.opts.Known = rg.Known(edited)
			l.logf("listing: an edit changes imports, names or constraints")
		}
	}
}

// load asks the go command, or golyze's own lister. first: no run came before.
func (l *listing) load(first bool) error {
	// The cores are mostly idle while go list runs. Half of them gave
	// the same wall time as all, for less CPU time. After a run, most
	// packages are cached and the parses would be wasted (lo's edit of
	// a file with constraints: 31% more CPU time).
	if ctxt, ok := load.BuildContext(l.opts); ok && first {
		l.pre = check.StartPreparse(l.fset, ctxt, max(1, procs(l.o.Procs)/2), func(fn func(string, []fs.DirEntry)) { load.PatternDirs(l.opts, fn) })
	}
	for {
		g, err := load.Load(l.opts)
		l.pre.Stop()
		if err != nil {
			return unlistedNeedsNewer(l.opts, err)
		}
		l.graph, l.listed = g, append(l.listed, g)
		l.logf("listed %d packages, %d roots (go list %v cpu, go env %v cpu, own lister %v wall%s)", len(g.Packages), len(g.Roots), g.ListCPU.Round(time.Millisecond), g.EnvCPU.Round(time.Millisecond), g.OwnWall.Round(time.Millisecond), map[bool]string{true: ", own lister declined: " + g.OwnFallback}[g.OwnFallback != ""])
		want, err := l.build.wanted(l.opts, l.lookup, g)
		if err != nil {
			return err
		}
		done := l.build.same(want)
		if l.build = want; done {
			return nil
		}
		// The packages that are listed tell which configurations apply, so
		// the guess can be wrong, once.
		l.logf("listing again: the configurations ask for the build tags %q and tests=%v", l.build.tags, l.build.tests)
		if err := g.WaitCgo(); err != nil {
			return err
		}
		l.opts.Tags, l.opts.Tests, l.opts.Known = l.build.tags, l.build.tests, nil
	}
}

// narrow leaves in the graph what the targets ask for, and fails for those that golyze
// cannot lint. skippedUnread is that of the manifest.
func (l *listing) narrow() (skippedUnread bool, err error) {
	// Also after Reload, whose graph is that of the go.mod files.
	l.graph.RaiseGo(l.o.RaiseGo)
	if err := moduleNeedsNewer(l.graph); err != nil {
		return false, err
	}
	if l.opts.Tests {
		l.graph.DropTests(func(dir string) bool {
			c, err := l.lookup.In(dir)
			return err == nil && c.IgnoresTestsIn(dir)
		})
	}
	if err := l.targets.unmatched(l.opts, l.graph, l.lookup, l.o.Named); err != nil {
		return false, err
	}
	skippedUnread, err = unreadTargets(l.o, l.graph, l.opts.Tags)
	if err != nil {
		return false, err
	}
	skippedTarget, err := l.targets.unimportable(l.o, l.buildOf(), l.opts, l.graph)
	if err != nil {
		return false, err
	}
	if err := l.targets.narrow(l.opts, l.graph); err != nil {
		return false, err
	}
	return skippedUnread || skippedTarget, nil
}

// buildOf is the build of the listing.
func (l *listing) buildOf() *buildOf {
	return &buildOf{l.o.Dir, l.lookup, func() map[string]string { return l.graph.GoEnv }, l.opts.Tags}
}
