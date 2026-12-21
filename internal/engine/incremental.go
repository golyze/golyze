package engine

import (
	"bytes"
	"encoding/gob"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wadackel/golyze/internal/cache"
	"github.com/wadackel/golyze/internal/load"
	"github.com/wadackel/golyze/internal/report"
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
type pkgEntry struct {
	Deps        []depRef
	API         cache.Key
	FactsDigest cache.Key
	Facts       []byte
	Issues      []report.Issue
}

type depRef struct {
	ID          string
	API         cache.Key
	FactsDigest cache.Key
}

// pkgState is a package's standing during one run.
type pkgState struct {
	key     cache.Key
	entry   *pkgEntry // the entry found by key, valid or not
	decided bool      // api, digest and facts are final
	miss    bool      // computed in this run
	api     cache.Key
	// apiOwn and apiNamed are apiHash's results for a package computed in
	// this run; api combines them with deepAPI once the named packages'
	// hashes are known (apiDone).
	apiOwn   cache.Key
	apiNamed []*types.Package
	apiDone  bool
	digest   cache.Key
	facts    []byte
	issues   []report.Issue
	// skipped: no package of the run refers to it in the source it checks,
	// so it was neither taken from the cache nor computed.
	skipped bool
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

func readEntry(store *cache.Store, k cache.Key) *pkgEntry {
	if store == nil {
		return nil
	}
	b, ok := store.Get("pkg", k)
	if !ok {
		return nil
	}
	var e pkgEntry
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&e) != nil {
		return nil
	}
	return &e
}

func writeEntry(store *cache.Store, k cache.Key, e *pkgEntry) {
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(e) == nil {
		_ = store.Put("pkg", k, buf.Bytes())
	}
}

// apiHash hashes what a package offers the type check of its importers,
// without positions: an edit that only moves declarations keeps the hash,
// so importers stay cached. Unexported types count, since exported
// declarations can expose them (an unexported field's type changes
// assignability and sizes). Unexported functions, variables and constants
// do not: importers cannot name them, and cgo gives its helpers names
// derived from a hash of the package's files.
//
// Each object is written into one buffer that goes to the hash, since
// types.ObjectString's string per object was most of the hash's time
// (4% of prometheus's CPU time).
//
// Types of other packages are written by name, so the hash leaves out
// what they are; it also returns those packages, whose API hashes
// deepAPI adds.
func apiHash(pkg *types.Package) (cache.Key, []*types.Package) {
	h := cache.NewHasher("api").String(pkg.Path()).String(pkg.Name())
	var named []*types.Package
	seen := map[*types.Package]bool{pkg: true}
	qual := func(p *types.Package) string {
		if !seen[p] {
			seen[p] = true
			named = append(named, p)
		}
		return p.Path()
	}
	var buf bytes.Buffer
	flush := func() {
		h.Bytes(buf.Bytes())
		buf.Reset()
	}
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if _, isType := obj.(*types.TypeName); !isType && !obj.Exported() {
			continue
		}
		writeObject(&buf, obj, qual)
		flush()
		switch obj := obj.(type) {
		case *types.Const:
			h.String(obj.Val().ExactString()).Int(int64(obj.Val().Kind()))
		case *types.TypeName:
			types.WriteType(&buf, obj.Type().Underlying(), qual)
			flush()
			if named, ok := obj.Type().(*types.Named); ok {
				for i := range named.NumMethods() {
					writeObject(&buf, named.Method(i), qual)
					flush()
				}
				if tps := named.TypeParams(); tps != nil {
					for i := range tps.Len() {
						types.WriteType(&buf, tps.At(i).Constraint(), qual)
						flush()
					}
				}
			}
		}
	}
	sort.Slice(named, func(i, j int) bool { return named[i].Path() < named[j].Path() })
	return h.Sum(), named
}

// deepAPI is the API hash importers compare: the package's own, with the
// API hash of every package its API names. An importer can see through
// such a type without importing its package (d.New().F.Y, where F's type
// is another package's struct), so a change there must reach it. api
// gives a named package's hash and whether it is known; an unknown one
// makes the result match no other run.
func deepAPI(own cache.Key, named []*types.Package, api func(path string) (cache.Key, bool)) cache.Key {
	h := cache.NewHasher("deepapi").Key(own)
	for _, p := range named {
		k, ok := api(p.Path())
		if !ok {
			k = runNonce
		}
		h.String(p.Path()).Key(k)
	}
	return h.Sum()
}

// runNonce stands for what a run could not hash, so that it matches no
// other run.
var runNonce = cache.NewHasher("nonce").Int(time.Now().UnixNano()).Int(int64(os.Getpid())).Sum()

// pkgsByPath indexes the packages p depends on, directly or not, by path:
// the package a type of p's dependencies names is among them.
func pkgsByPath(p *load.Package) map[string]*load.Package {
	out := map[string]*load.Package{}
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
	return out
}

// writeObject writes what types.ObjectString tells of a package-level
// object or method: its kind, name and type, a method's receiver, and
// what an alias stands for.
func writeObject(buf *bytes.Buffer, obj types.Object, qual types.Qualifier) {
	switch obj := obj.(type) {
	case *types.Func:
		buf.WriteString("func ")
		sig := obj.Signature()
		if recv := sig.Recv(); recv != nil {
			types.WriteType(buf, recv.Type(), qual)
			buf.WriteByte(' ')
		}
		buf.WriteString(obj.Name())
		types.WriteSignature(buf, sig, qual)
		return
	case *types.Var:
		buf.WriteString("var ")
	case *types.Const:
		buf.WriteString("const ")
	case *types.TypeName:
		buf.WriteString("type ")
		buf.WriteString(obj.Name())
		if alias, ok := obj.Type().(*types.Alias); ok {
			buf.WriteString(" = ")
			if tps := alias.TypeParams(); tps != nil {
				for i := range tps.Len() {
					types.WriteType(buf, tps.At(i).Constraint(), qual)
					buf.WriteByte(',')
				}
			}
			types.WriteType(buf, alias.Rhs(), qual)
		}
		return
	default:
		buf.WriteString(obj.String())
		return
	}
	buf.WriteString(obj.Name())
	buf.WriteByte(' ')
	types.WriteType(buf, obj.Type(), qual)
}

// fileStamp records a file as last seen, so an unchanged file is not read
// again to hash it.
type fileStamp struct {
	Path  string
	Size  int64
	MTime int64
	Hash  cache.Key
}

// files hashes file contents, reusing the previous run's hash for a file
// whose size and modification time are unchanged. A file modified within
// the clock's resolution of the previous run is read again: an edit in the
// same tick keeps the modification time.
type files struct {
	mu   sync.Mutex
	prev map[string]fileStamp
	// prevHeaders holds the previous run's constraint headers, nonzero
	// only.
	prevHeaders map[string]cache.Key
	written     int64
	seen        map[string]*seenFile
	sem         chan struct{} // bounds hashAll's reads across packages
}

// lookupLimit bounds the package lookups and, across them, the files
// hashAll reads at once. Four kept sys's gain with a tenth of the extra
// CPU time, but made the lookup 3ms slower on containerd and tailscale,
// whose many packages already read this many files at once.
const lookupLimit = 16

// seenFile is one file's stamp in this run, computed once even when
// packages sharing the file (a package and its test variant) ask together.
type seenFile struct {
	once   sync.Once
	st     fileStamp
	header cache.Key // constraintHeader of a Go file
	ok     bool
}

const mtimeSlack = 2e9 // ns

func newFiles(prev *manifest) *files {
	f := &files{prev: map[string]fileStamp{}, seen: map[string]*seenFile{}, sem: make(chan struct{}, lookupLimit)}
	if prev != nil {
		f.written = prev.Written
		for _, st := range prev.Files {
			f.prev[st.Path] = st
		}
	}
	return f
}

func (f *files) hash(path string) (cache.Key, bool) {
	f.mu.Lock()
	e := f.seen[path]
	if e == nil {
		e = &seenFile{}
		f.seen[path] = e
	}
	prev, hadPrev := f.prev[path]
	f.mu.Unlock()
	e.once.Do(func() {
		fi, err := os.Stat(path)
		if err != nil {
			return
		}
		st := fileStamp{Path: path, Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
		if hadPrev && prev.Size == st.Size && prev.MTime == st.MTime && st.MTime < f.written-mtimeSlack {
			st.Hash, e.header = prev.Hash, f.prevHeaders[path]
		} else {
			b, err := os.ReadFile(path)
			if err != nil {
				return
			}
			st.Hash = cache.NewHasher("file").Bytes(b).Sum()
			if strings.HasSuffix(path, ".go") {
				e.header = constraintHeader(b)
			}
		}
		e.st, e.ok = st, true
	})
	return e.st.Hash, e.ok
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

// headers returns the nonzero constraint headers of the files hashed in
// this run.
func (f *files) headers() []headerStamp {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []headerStamp
	for _, e := range f.seen {
		if e.ok && e.header != (cache.Key{}) {
			out = append(out, headerStamp{e.st.Path, e.header})
		}
	}
	return out
}

// immutable reports a package whose files cannot change without its
// identity changing: the standard library of one toolchain, and modules in
// the module cache.
func immutable(p *load.Package, modcache string) bool {
	if p.Standard {
		return true
	}
	return p.Module != nil && modcache != "" && strings.HasPrefix(p.Dir, modcache+string(filepath.Separator))
}

// sourceHash identifies a package's own inputs.
func sourceHash(p *load.Package, g *load.Graph, f *files) (cache.Key, bool) {
	h := cache.NewHasher("src").String(p.ID)
	lists := [][]string{p.Sources, p.OtherFiles, p.Ignored, p.Embed}
	switch {
	case p.Standard:
		h.String("std").String(g.Toolchain)
	case immutable(p, g.GoEnv["GOMODCACHE"]):
		h.String("mod").String(p.Module.Path).String(p.Module.Version)
	default:
		keys, ok := f.hashAll(slices.Concat(lists...))
		if !ok {
			return cache.Key{}, false
		}
		for _, l := range lists {
			h.Int(int64(len(l)))
			for _, name := range l {
				h.String(name).Key(keys[0])
				keys = keys[1:]
			}
		}
		h.Int(int64(len(p.Errors)))
		for _, e := range p.Errors {
			h.String(e)
		}
		// Linters that read go.mod (gomodguard, gomoddirectives) report from it.
		if p.Module != nil && p.Module.Dir != "" {
			k, _ := f.hash(filepath.Join(p.Module.Dir, "go.mod"))
			h.Key(k)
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
func needed(g *load.Graph) []*load.Package {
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
	for _, r := range g.Roots {
		visit(r)
	}
	return out
}

// skipUnreferenced takes each package's imports from its entry, which
// records those its checked source refers to, and marks skipped the
// packages that no root reaches through them. A package without an entry
// reaches all its imports until it is computed.
func skipUnreferenced(g *load.Graph, order []*load.Package, state map[*load.Package]*pkgState) {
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
	for _, r := range g.Roots {
		if state[r] != nil {
			visit(r)
		}
	}
	for _, p := range order {
		if st := state[p]; !seen[p] && !st.decided {
			st.decided, st.skipped = true, true
		}
	}
}

func deps(p *load.Package) []*load.Package {
	return slices.DeleteFunc(slices.Clone(p.Imports), func(d *load.Package) bool { return d.IsTestMain() })
}

func depRefs(p *load.Package, state map[*load.Package]*pkgState) []depRef {
	ds := state[p].depList(p)
	out := make([]depRef, len(ds))
	for i, d := range ds {
		st := state[d]
		out[i] = depRef{d.ID, st.api, st.digest}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func valid(e *pkgEntry, refs []depRef) bool {
	return e != nil && slices.Equal(e.Deps, refs)
}
