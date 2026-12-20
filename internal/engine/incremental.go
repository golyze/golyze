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
	digest  cache.Key
	facts   []byte
	issues  []report.Issue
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
func apiHash(pkg *types.Package) cache.Key {
	h := cache.NewHasher("api").String(pkg.Path()).String(pkg.Name())
	qual := func(p *types.Package) string { return p.Path() }
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if _, isType := obj.(*types.TypeName); !isType && !obj.Exported() {
			continue
		}
		h.String(types.ObjectString(obj, qual))
		switch obj := obj.(type) {
		case *types.Const:
			h.String(obj.Val().ExactString()).Int(int64(obj.Val().Kind()))
		case *types.TypeName:
			h.String(types.TypeString(obj.Type().Underlying(), qual))
			if named, ok := obj.Type().(*types.Named); ok {
				for i := range named.NumMethods() {
					h.String(types.ObjectString(named.Method(i), qual))
				}
				if tps := named.TypeParams(); tps != nil {
					for i := range tps.Len() {
						h.String(types.TypeString(tps.At(i).Constraint(), qual))
					}
				}
			}
		}
	}
	return h.Sum()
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
	mu      sync.Mutex
	prev    map[string]fileStamp
	written int64
	seen    map[string]fileStamp
}

const mtimeSlack = 2e9 // ns

func (f *files) hash(path string) (cache.Key, bool) {
	f.mu.Lock()
	if st, ok := f.seen[path]; ok {
		f.mu.Unlock()
		return st.Hash, true
	}
	prev, hadPrev := f.prev[path]
	f.mu.Unlock()
	fi, err := os.Stat(path)
	if err != nil {
		return cache.Key{}, false
	}
	st := fileStamp{Path: path, Size: fi.Size(), MTime: fi.ModTime().UnixNano()}
	if hadPrev && prev.Size == st.Size && prev.MTime == st.MTime && st.MTime < f.written-mtimeSlack {
		st.Hash = prev.Hash
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			return cache.Key{}, false
		}
		st.Hash = cache.NewHasher("file").Bytes(b).Sum()
	}
	f.mu.Lock()
	f.seen[path] = st
	f.mu.Unlock()
	return st.Hash, true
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
		for _, l := range lists {
			h.Int(int64(len(l)))
			for _, name := range l {
				k, ok := f.hash(name)
				if !ok {
					return cache.Key{}, false
				}
				h.String(name).Key(k)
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

func deps(p *load.Package) []*load.Package {
	return slices.DeleteFunc(slices.Clone(p.Imports), func(d *load.Package) bool { return d.IsTestMain() })
}

func depRefs(p *load.Package, state map[*load.Package]*pkgState) []depRef {
	ds := deps(p)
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
