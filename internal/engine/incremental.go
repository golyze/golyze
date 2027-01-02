package engine

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"go/types"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/report"
)

// pkgEntry is what the cache keeps per package: what dependents need (the
// public API hash and facts) and, for linted packages, the issues after
// per-package filtering.
//
// An entry is found by the package's own inputs (sources, configuration,
// build) and is valid when the dependencies it was computed with still
// have the same API hash and facts. That is the early cutoff: an edit that
// leaves a package's API and facts alone leaves its importers' entries
// valid.
//
// Refs, when set, holds what the package refers to in its dependencies:
// with it, a dependency's API may change as long as those objects do not.
type pkgEntry struct {
	Deps    []depRef
	Surface surface
	Facts   factSet
	Outcome storedOutcome
	// Shown are the declarations of dependencies that are on a line whose
	// number is in a finding. The entry holds while their files are the same up
	// to those lines.
	Shown []shownDeclaration
	Refs  []byte // an encoded refSet
	// Bodies are packages of other modules whose function bodies the outcome or the
	// facts come from, with those that they import. The entry holds while their sources
	// are the same. The ones that no edit can change (frozenAPIs) are not among them.
	Bodies bodiesRead
	// Config is scope.wholeKey, when the entry depends on more of the
	// configurations than its key covers.
	Config cache.Key
	// Headers are load.Built.Headers, without which the entry does not hold.
	Headers []load.Header
	// Checkout is the repository that the files which the outcome names were in.
	Checkout string
	// Own: it holds only in Checkout (see pkgEntry.shareable), and has a key for that.
	Own bool
}

// cachedPackage is an entry that was read, with its outcome restored.
type cachedPackage struct {
	pkgEntry
	outcome outcome
}

type depRef struct {
	ID  string
	API cache.Key
	// FactsDigest covers surface.Beyond too when there is one.
	FactsDigest cache.Key
}

// pkgState is where a package stands while decide goes through the packages.
type pkgState struct {
	key   cache.Key
	entry *cachedPackage // found by key, valid or not
	miss  bool           // computed in this run
	// decided: surface and outcome are final.
	decided bool
	surface surface
	facts   factSet
	outcome outcome
	bundled bool // a standard library package decided from the bundle
	// broken: computed, and failed to parse or check, or imports such a
	// package.
	broken bool
	// wrong: computed, and passes this type error to its importers, which report it.
	wrong string
	// unparsed: computed, and did not parse (see importersOfUnparsed).
	unparsed bool
	// types are those of a computed package when an importer may compare
	// against them.
	types  *types.Package
	errors []TypeError // of a package with an edited file
	// rewrite: the entry was found valid through its refSet, so it is
	// written again with refs, which has the dependencies' new API hashes.
	rewrite bool
	refs    []byte
	unshown []error // see unitIssues
	// pruned: deps lists the imports the package was checked against, as
	// its entry records them; otherwise it is checked against all.
	pruned bool
	deps   []*load.Package
}

func (st *pkgState) depList(p *load.Package) []*load.Package {
	if st.pruned {
		return st.deps
	}
	return deps(p)
}

func readEntry(store *cache.Store, k cache.Key) *cachedPackage {
	if store == nil {
		return nil
	}
	b, ok := store.Get(cache.Package, k)
	if !ok {
		return nil
	}
	var e pkgEntry
	if e.decode(b) != nil {
		return nil
	}
	o, ok := e.Outcome.restore()
	if !ok || !o.checked() {
		return nil
	}
	return &cachedPackage{e, o}
}

func writeEntry(store *cache.Store, k cache.Key, e pkgEntry, o outcome) {
	e.Outcome = o.stored()
	if b, err := e.encode(); err == nil {
		_ = store.Put(cache.Package, k, b)
	}
}

// pkgKey is the key of a package's entry. That of one with shipped facts holds
// only the others.
func pkgKey(p *load.Package, config, build, src cache.Key, root, shipped bool) cache.Key {
	return cache.NewHasher("pkg").Key(config).Key(build).Key(src).String(p.ID).Int(boolInt(root)).Int(boolInt(shipped)).Sum()
}

// replacedKey is where the entry under k goes when one for other dependencies takes its
// place.
func replacedKey(k cache.Key, deps []depRef) cache.Key {
	h := cache.NewHasher("replaced").Key(k)
	for _, d := range deps {
		h.String(d.ID).Key(d.API).Key(d.FactsDigest)
	}
	return h.Sum()
}

// readsGoMod reports whether go.mod is in the source hash of a package.
func readsGoMod(checks []*linters.Check) bool {
	return slices.ContainsFunc(checks, func(c *linters.Check) bool { return !c.IgnoresGoMod })
}

// mostlyCached reports whether the cache has an entry with all rules for most
// roots, by a look at some of them all over the module. A run then computes
// little more than an edit changed.
func (s *scope) mostlyCached(o Options, store *cache.Store, g *load.Graph, roots []*load.Package, ft *files, tags []string) bool {
	if store == nil {
		return false
	}
	const looks = 50
	_, rootKey := s.keys(o)
	build, goMod := buildKey(g, tags, o.checkout), readsGoMod(s.checks)
	looked, found := 0, 0
	for i := 0; i < len(roots); i += 1 + len(roots)/looks {
		p := roots[i]
		looked++
		if src, ok := sourceHash(p, g, ft, goMod, o.checkout); ok {
			if _, ok := store.Get(cache.Package, pkgKey(p, rootKey(p), build, src, true, false)); ok {
				found++
			}
		}
	}
	return found > looked/2
}

// apiHash hashes what a package offers the type check of its importers,
// without positions: an edit that only moves declarations keeps the hash,
// so importers stay cached. Unexported types count, since exported
// declarations can expose them (an unexported field's type changes
// assignability and sizes). Unexported functions, variables and constants
// do not: importers cannot name them, and cgo gives its helpers names
// derived from a hash of the package's files.
//
// Types of other packages are written by name, so the hash leaves out
// what they are; it also returns those outside the standard library that
// the API names, whose hashes deepAPI adds. The objects are encoded as
// objectHasher describes them, in one stream: describing each on its own
// cost a cold run more than the rest of the cache, and importers ask for
// few of them.
//
// all adds the unexported ones, for a rule that may look any name up.
func apiHash(pkg *types.Package, oh *objectHasher, all bool) (cache.Key, []*types.TypeName) {
	var foreign []*types.TypeName
	seen := map[*types.TypeName]bool{}
	e := encoders.Get().(*typeEncoder)
	defer encoders.Put(e)
	e.reset(oh, func(tn *types.TypeName) {
		p := tn.Pkg()
		if k, ok := oh.frozen(p.Path()); ok && p != pkg {
			e.buf = append(e.buf, k[:]...)
			return
		}
		if p != pkg && !seen[tn] && !oh.isStd(p) {
			seen[tn] = true
			foreign = append(foreign, tn)
		}
	})
	e.str(pkg.Path())
	e.str(pkg.Name())
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if _, isType := obj.(*types.TypeName); !isType && !obj.Exported() && !all {
			continue
		}
		e.object(obj)
	}
	return cache.Key(sha256.Sum256(e.buf)), foreign
}

// deepAPI is the API hash importers compare: the package's own, with the
// hash of every type of another package that its API names, outside the
// standard library. An importer can see through such a type without
// importing its package (d.New().F.Y, where F's type is another package's
// struct), so a change to it must reach the importer; a change elsewhere
// in that package need not.
func deepAPI(own cache.Key, foreign []*types.TypeName, oh *objectHasher) cache.Key {
	h := cache.NewHasher("deepapi").Key(own)
	sorted := slices.Clone(foreign)
	sort.Slice(sorted, func(i, j int) bool { return objectID(sorted[i]) < objectID(sorted[j]) })
	for _, tn := range sorted {
		h.String(objectID(tn)).Key(oh.hash(tn))
	}
	return h.Sum()
}

// addPkgsByPath adds to out the packages p depends on, directly or not, by path:
// the package a type of p's dependencies names is among them.
func addPkgsByPath(out map[string]*load.Package, p *load.Package) {
	var walk func(q *load.Package)
	walk = func(q *load.Package) {
		for _, d := range deps(q) {
			if _, ok := out[d.PkgPath]; !ok {
				out[d.PkgPath] = d
				walk(d)
			}
		}
	}
	walk(p)
}

// fileStamp records a file as last seen, so an unchanged file is not read
// again to hash it.
type fileStamp struct {
	Path string
	// Size is noFile or unreadFile when golyze has not read the file.
	Size  int64
	MTime int64
	Hash  cache.Key
	// Mode is what modeOf makes of the file's permissions.
	Mode uint32
}

const (
	// noFile is the size of a path that held nothing. A link that leads nowhere
	// is not nothing: as a configuration, it is one that cannot be read.
	noFile = -1
	// unreadFile is the size of a file that go lists and golyze could not read. The
	// stamp holds while there is still nothing to read, or a repository with a
	// link to code that is not generated would be linted again in each run.
	unreadFile = -2
)

func newFileStamp(path string, fi fs.FileInfo) fileStamp {
	return fileStamp{Path: path, Size: fi.Size(), MTime: fi.ModTime().UnixNano(), Mode: modeOf(fi, 0o644)}
}

// holds reports whether fi is as the stamp has it, the content aside.
func (st fileStamp) holds(fi fs.FileInfo) bool {
	return fi.Size() == st.Size && fi.ModTime().UnixNano() == st.MTime && modeOf(fi, 0o644) == st.Mode
}

// holdsWithout reports whether the stamp holds when os.Stat fails with err.
func (st fileStamp) holdsWithout(err error) bool {
	switch st.Size {
	case noFile:
		return errors.Is(err, fs.ErrNotExist) && !config.Exists(st.Path)
	case unreadFile:
		return !errors.Is(err, fs.ErrPermission)
	}
	return false
}

// files hashes file contents, reusing the previous run's hash for a file
// whose size and modification time are unchanged. A file modified within
// the clock's resolution of the previous run is read again: an edit in the
// same tick keeps the modification time.
type files struct {
	mu   sync.Mutex
	prev map[string]fileStamp
	// prevHeaders holds the previous run's listing texts, nonzero only.
	prevHeaders map[string]listingText
	written     int64
	seen        map[string]*seenFile
	sem         chan struct{} // bounds hashAll's reads across packages
	sources     *load.Sources // the own lister's reads; nil reads from disk
	start       time.Time     // of the run
	edited      *edited       // whose files nothing else writes
	// changed are the files of which the run may have read another text than the
	// one it hashed.
	changed    map[string]bool
	anyChanged atomic.Bool
}

// lookupLimit bounds the package lookups and, across them, the files
// hashAll reads at once. Four kept sys's gain with a tenth of the extra
// CPU time, but made the lookup 3ms slower on containerd and tailscale,
// whose many packages already read this many files at once.
const lookupLimit = 16

// seenFile is one file's stamp in this run, computed once even when
// packages sharing the file (a package and its test variant) ask together.
type seenFile struct {
	once sync.Once
	st   fileStamp
	text listingText
	ok   bool
}

const mtimeSlack = 2e9 // ns

func newFiles(prev *manifest) *files {
	f := &files{prev: map[string]fileStamp{}, seen: map[string]*seenFile{}, sem: make(chan struct{}, lookupLimit), edited: &edited{}, changed: map[string]bool{}}
	if prev != nil {
		f.written = prev.Written
		for _, st := range prev.Files {
			f.prev[st.Path] = st
		}
	}
	return f
}

func (f *files) hash(path string) (cache.Key, bool) {
	e := f.see(path)
	return e.st.Hash, e.ok
}

func (f *files) see(path string) *seenFile {
	f.mu.Lock()
	e := f.seen[path]
	if e == nil {
		e = &seenFile{}
		f.seen[path] = e
	}
	prev, hadPrev := f.prev[path]
	f.mu.Unlock()
	e.once.Do(func() {
		read, fi, listed := f.sources.Stamped(path)
		if !listed {
			var err error
			if fi, err = os.Stat(path); err != nil {
				return
			}
			read = nil
		}
		st := newFileStamp(path, fi)
		if hadPrev && prev.Size == st.Size && prev.MTime == st.MTime && st.MTime < f.written-mtimeSlack {
			st.Hash, e.text = prev.Hash, f.prevHeaders[path]
		} else {
			b := read
			if b == nil {
				var err error
				if b, err = os.ReadFile(path); err != nil {
					return
				}
			}
			st.Hash = contentHash(b)
			e.text = readListingText(path, b)
		}
		e.st, e.ok = st, true
	})
	return e
}

// verify is called once the run has read files that are in a source hash, and
// notes those that may have had another text then than when they were hashed.
// texts has the IDs of texts that were read. An edit is told as between two
// runs, by size and modification time, and one before the hash by a time after
// the start of the run.
func (f *files) verify(names []string, texts map[string]report.TextID) {
	for _, name := range names {
		if f.edited.wrote(name) {
			continue
		}
		e := f.see(name)
		if !e.ok { // it is in no key, and the manifest tells when it can be read
			continue
		}
		text, read := texts[name]
		fi, err := os.Stat(name)
		if err == nil && e.st.holds(fi) && !during(e.st.MTime, f.start) && (!read || cache.Key(text) == e.st.Hash) {
			continue
		}
		f.mu.Lock()
		f.changed[name] = true
		f.mu.Unlock()
		f.anyChanged.Store(true)
	}
}

// verifyHashed is verify for a file that need not be in a source hash.
func (f *files) verifyHashed(name string) {
	f.mu.Lock()
	hashed := f.seen[name] != nil
	f.mu.Unlock()
	if hashed {
		f.verify([]string{name}, nil)
	}
}

// changedFile returns a file that verify noted, or "".
func (f *files) changedFile() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.changed) == 0 {
		return ""
	}
	return slices.Min(slices.Collect(maps.Keys(f.changed)))
}

// changedFor reports whether verify noted a file of p, or of a package that p
// depends on. The result of p is not that of its key and its dependencies then.
func (f *files) changedFor(p *load.Package, g *load.Graph, goMod bool) bool {
	if !f.anyChanged.Load() {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(needed([]*load.Package{p}), func(d *load.Package) bool {
		return slices.ContainsFunc(hashedFiles(d, g, goMod), func(name string) bool { return f.changed[name] })
	})
}

// during reports whether a file with this modification time changed after start.
// A time still to come is not from a change.
func during(mtime int64, start time.Time) bool {
	return start.UnixNano() <= mtime && mtime <= time.Now().UnixNano()
}

// hashAll hashes names, reading the files the previous run did not record
// in parallel. Reading one package's files one after another put sys's 7MB
// of files excluded by build constraints, which only hashing reads, on the
// run's critical path. A recorded file usually needs only a stat: sent
// through sem, those stats lost the parallelism of the concurrent package
// lookups, and edits on fyne and containerd took 2 to 8% longer.
func (f *files) hashAll(names []string) ([]cache.Key, bool) {
	keys := make([]cache.Key, len(names))
	oks := make([]bool, len(names))
	var wg sync.WaitGroup
	for i, name := range names {
		if _, recorded := f.prev[name]; recorded {
			keys[i], oks[i] = f.hash(name)
			continue
		}
		f.sem <- struct{}{}
		wg.Go(func() {
			keys[i], oks[i] = f.hash(name)
			<-f.sem
		})
	}
	wg.Wait()
	return keys, !slices.Contains(oks, false)
}

// stamps returns the stamps of the files hashed in this run.
func (f *files) stamps() []fileStamp {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fileStamp
	for _, e := range f.seen {
		if e.ok {
			out = append(out, e.st)
		}
	}
	return out
}

// headers returns the nonzero listing texts of the files hashed in this
// run.
func (f *files) headers() []headerStamp {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []headerStamp
	for _, e := range f.seen {
		if e.ok && e.text != (listingText{}) {
			out = append(out, headerStamp{e.st.Path, e.text})
		}
	}
	return out
}

// frozenAPIs gives the API hash of each package no edit can change: an
// immutable one whose dependencies are all frozen too. The hash is its
// key's with its dependencies' frozen hashes: its types change only with
// one of those, so they need not be described, and what refers to them
// needs no record either. Hashes are computed when asked for: an edit run
// asks for few, and hashing every package's took tailscale's 2ms.
type frozenAPIs struct {
	state    map[*load.Package]*pkgState
	modcache load.ModCache
	// modules finds a module cache package by path; only those, of the
	// packages outside the standard library, can be frozen.
	modules func() map[string]*load.Package
	mu      sync.Mutex
	keys    sync.Map // *load.Package → frozenKey
}

type frozenKey struct {
	key cache.Key
	ok  bool
}

func newFrozenAPIs(order []*load.Package, state map[*load.Package]*pkgState, modcache load.ModCache) *frozenAPIs {
	f := &frozenAPIs{state: state, modcache: modcache}
	f.modules = sync.OnceValue(func() map[string]*load.Package {
		// Hashes look a package up by path: a path with two variants (a
		// module cache package rebuilt for a test of the main module that
		// it imports) could take the frozen one's hash for the other's.
		m := map[string]*load.Package{}
		twice := map[string]bool{}
		for _, p := range order {
			if p.Standard {
				continue
			}
			if _, ok := m[p.PkgPath]; ok || twice[p.PkgPath] {
				delete(m, p.PkgPath)
				twice[p.PkgPath] = true
				continue
			}
			if modcache.Immutable(p) {
				m[p.PkgPath] = p
			}
		}
		return m
	})
	return f
}

// key returns p's frozen API hash, or false when p is not frozen.
func (f *frozenAPIs) key(p *load.Package) (cache.Key, bool) {
	if v, ok := f.keys.Load(p); ok {
		k := v.(frozenKey)
		return k.key, k.ok
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	k := f.visit(p)
	return k.key, k.ok
}

// module returns the frozen API hash of the module cache package at path.
func (f *frozenAPIs) module(path string) (cache.Key, bool) {
	if p := f.modules()[path]; p != nil {
		return f.key(p)
	}
	return cache.Key{}, false
}

// visit computes p's hash with f.mu held.
func (f *frozenAPIs) visit(p *load.Package) frozenKey {
	if v, ok := f.keys.Load(p); ok {
		return v.(frozenKey)
	}
	k := f.compute(p)
	f.keys.Store(p, k)
	return k
}

func (f *frozenAPIs) compute(p *load.Package) frozenKey {
	st := f.state[p]
	var base cache.Key
	switch {
	case st == nil:
		return frozenKey{}
	case st.bundled: // keyed by toolchain
		base = st.surface.API
	case st.key != cache.Key{} && f.modcache.Immutable(p):
		base = st.key
	default:
		return frozenKey{}
	}
	ds := slices.SortedFunc(slices.Values(deps(p)), func(a, b *load.Package) int { return strings.Compare(a.ID, b.ID) })
	h := cache.NewHasher("frozen").Key(base)
	for _, d := range ds {
		k := f.visit(d)
		if !k.ok {
			return frozenKey{}
		}
		h.String(d.ID).Key(k.key)
	}
	return frozenKey{h.Sum(), true}
}

// hashedFiles are the files whose contents are in the source hash of p.
func hashedFiles(p *load.Package, g *load.Graph, goMod bool) []string {
	if p.Standard || g.ModCache().Immutable(p) {
		return nil
	}
	names := slices.Concat(p.Sources, p.OtherFiles, p.Ignored, p.Embed)
	if goMod {
		names = append(names, goModsOf(p)...)
	}
	return names
}

// goModsOf returns the go.mod of p's module, and with -modfile also that file,
// which a rule reads as pass.Module.GoMod.
func goModsOf(p *load.Package) []string {
	m := p.Module
	if m == nil || m.Dir == "" {
		return nil
	}
	names := []string{filepath.Join(m.Dir, "go.mod")}
	if m.GoMod != "" && m.GoMod != names[0] {
		names = append(names, m.GoMod)
	}
	return names
}

// sourceHash identifies a package's own inputs. goMod adds the contents of
// its module's go.mod, for checks that may read the file.
//
// What the listing says of its imports is among them. The entry lists only the
// imports that the source refers to by name, and none that is refused, so an
// edit that gives one of the others its name back, or ends an import cycle,
// would not be compared.
func sourceHash(p *load.Package, g *load.Graph, f *files, goMod bool, at checkout) (cache.Key, bool) {
	// The name of an external test package comes from a file that is not its own.
	h := cache.NewHasher("src").String(p.ID).String(p.Name)
	// Go puts some of them here for another package, which is not in this hash.
	for _, r := range p.Refusals {
		h.String(filepath.Base(r.At.Filename)).Int(int64(r.At.Line)).String(r.Text)
	}
	if !p.Standard {
		h.Int(int64(len(p.SrcImports)))
		for _, path := range p.SrcImports {
			// %#v writes every field, also one added later.
			h.String(path).String(fmt.Sprintf("%#v", p.Stated(path)))
		}
	}
	if c, err := g.PkgConfig(p); err != nil {
		return cache.Key{}, false
	} else if c != nil {
		h.String(c.Answer)
	}
	if p.RunsCgo {
		for _, kv := range load.CompilerEnv(nil) {
			h.String(kv)
		}
	}
	if p.Cgo && !p.Standard {
		h.String(at.dir) // cgo, the compiler and the headers are told where the files are
	}
	lists := [][]string{p.Sources, p.OtherFiles, p.Ignored, p.Embed}
	switch {
	case p.Standard:
		h.String("std").String(g.Toolchain).Int(boolInt(p.RunsCgo))
	case g.ModCache().Immutable(p):
		// The path and version are those that go.mod requires, also when another version or
		// module replaces them. The directory names the one that the files are of.
		h.String("mod").String(p.Module.Path).String(p.Module.Version).String(strings.TrimPrefix(p.Dir, string(g.ModCache())))
	default:
		keys, ok := f.hashAll(slices.Concat(lists...))
		if !ok {
			return cache.Key{}, false
		}
		for _, l := range lists {
			h.Int(int64(len(l)))
			for _, name := range l {
				h.String(at.name(name)).Key(keys[0])
				keys = keys[1:]
			}
		}
		h.Int(int64(len(p.Errors)))
		for _, e := range p.Errors {
			h.String(e)
		}
		if m := p.Module; m != nil {
			h.String(m.Path).String(m.Version).String(m.GoVersion)
		}
		if goMod {
			for _, name := range goModsOf(p) {
				k, _ := f.hash(name)
				h.Key(k)
			}
		}
		return h.Sum(), true
	}
	for _, l := range lists {
		h.Int(int64(len(l)))
		for _, name := range l {
			h.String(filepath.Base(name))
		}
	}
	return h.Sum(), true
}

// needed lists the packages a run touches, dependencies first: the roots
// and everything they import, without test mains.
func needed(roots []*load.Package) []*load.Package {
	seen := map[*load.Package]bool{}
	var out []*load.Package
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		if seen[p] || p.IsTestMain() {
			return
		}
		seen[p] = true
		for _, d := range p.Imports {
			visit(d)
		}
		out = append(out, p)
	}
	for _, r := range roots {
		visit(r)
	}
	return out
}

// skipUnreferenced takes each package's imports from its entry, which
// records those its checked source refers to, and decides that the packages
// that no root reaches through them are unreferenced. A package without an entry
// reaches all its imports until it is computed.
func skipUnreferenced(g *load.Graph, roots []*load.Package, order []*load.Package, state map[*load.Package]*pkgState) {
	for _, p := range order {
		st := state[p]
		if st.decided || st.entry == nil {
			continue
		}
		ds := make([]*load.Package, 0, len(st.entry.Deps))
		for _, r := range st.entry.Deps {
			d := g.ByID[r.ID]
			if d == nil || state[d] == nil {
				ds = nil
				break
			}
			ds = append(ds, d)
		}
		if ds != nil || len(st.entry.Deps) == 0 {
			st.pruned, st.deps = true, ds
		}
	}
	seen := map[*load.Package]bool{}
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		if seen[p] {
			return
		}
		seen[p] = true
		for _, d := range state[p].depList(p) {
			visit(d)
		}
	}
	for _, r := range roots {
		if state[r] != nil {
			visit(r)
		}
	}
	for _, p := range order {
		if st := state[p]; !seen[p] && !st.decided {
			st.decided, st.outcome.Standing = true, unreferenced
		}
	}
}

// deps returns the packages p imports. The caller must not change the list.
func deps(p *load.Package) []*load.Package {
	if !slices.ContainsFunc(p.Imports, (*load.Package).IsTestMain) {
		return p.Imports
	}
	return slices.DeleteFunc(slices.Clone(p.Imports), func(d *load.Package) bool { return d.IsTestMain() })
}

func depRefs(p *load.Package, state map[*load.Package]*pkgState) []depRef {
	ds := state[p].depList(p)
	out := make([]depRef, len(ds))
	for i, d := range ds {
		out[i] = depRefOf(d, state[d])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// depRefOf returns what the entry of an importer records of d, whose state st is.
func depRefOf(d *load.Package, st *pkgState) depRef {
	r := depRef{d.ID, st.surface.API, st.facts.Digest}
	if st.surface.Beyond != nil {
		r.FactsDigest = st.surface.FactsBeyond
	}
	return r
}

func valid(e *cachedPackage, refs []depRef) bool {
	return e != nil && slices.Equal(e.Deps, refs)
}
