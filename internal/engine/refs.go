package engine

import (
	"bytes"
	"encoding/gob"
	"go/types"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/wadackel/golyze/internal/cache"
)

// depObjects records the package-level objects of one dependency that a
// package's checked source refers to, with one hash over theirs
// (objectHasher) from when the package was computed. While the hash is
// the same, a change to the rest of the dependency's API leaves the
// package's type check as it was.
type depObjects struct {
	Pkg   string // the dependency's load.Package ID
	Names []string
	Hash  cache.Key
}

// refSet is what a package refers to. Dot lists dependencies imported
// with a dot: any name they add can collide with the package's own, so a
// change to their API counts whatever the package refers to.
type refSet struct {
	Deps []depObjects
	Dot  []string
}

// encodeRefs encodes rs for pkgEntry.Refs. The entry keeps the bytes
// rather than the structure: a run with no change decodes every entry,
// and copying bytes costs it less than decoding the lists.
func encodeRefs(rs *refSet) []byte {
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(rs) != nil {
		return nil
	}
	return buf.Bytes()
}

func decodeRefs(b []byte) *refSet {
	if len(b) == 0 {
		return nil
	}
	var rs refSet
	if gob.NewDecoder(bytes.NewReader(b)).Decode(&rs) != nil {
		return nil
	}
	return &rs
}

// hashObjects hashes the objects of names in scope, or reports that one
// is missing.
func (oh *objectHasher) hashObjects(scope *types.Scope, names []string) (cache.Key, bool) {
	h := cache.NewHasher("objects")
	for _, n := range names {
		obj := scope.Lookup(n)
		if obj == nil {
			return cache.Key{}, false
		}
		h.String(n).Key(oh.hash(obj))
	}
	return h.Sum(), true
}

// objectHasher hashes a package-level object as its importers see it: its
// declaration, as apiHash writes it, with every defined type and alias
// the declaration names, transitively, in any package but the standard
// library, which only changes with the toolchain. An edit that adds a
// declaration or changes one the object does not reach keeps the hash.
//
// Types can name each other in cycles, so the objects are hashed by
// strongly connected component (Tarjan): a component's hash covers its
// members and the hashes of the components it reaches, which keeps the
// result independent of the order objects are asked for.
//
// Describing an object writes its types out, most of the work; that runs
// on the caller's goroutine, so callers describe in parallel, and only the
// walk over components takes the lock.
type objectHasher struct {
	isStd func(*types.Package) bool
	descs sync.Map // types.Object → objDesc
	deep  sync.Map // types.Object → cache.Key

	mu sync.Mutex // guards the component walk below

	next    int
	index   map[types.Object]int
	low     map[types.Object]int
	stack   []types.Object
	onStack map[types.Object]bool
}

type objDesc struct {
	key  cache.Key
	succ []types.Object // the types it names, outside the standard library
}

func newObjectHasher(isStd func(*types.Package) bool) *objectHasher {
	return &objectHasher{isStd: isStd, index: map[types.Object]int{}, low: map[types.Object]int{}, onStack: map[types.Object]bool{}}
}

func (oh *objectHasher) hash(obj types.Object) cache.Key {
	if k, ok := oh.deep.Load(obj); ok {
		return k.(cache.Key)
	}
	// Describe what obj reaches before taking the lock.
	seen := map[types.Object]bool{obj: true}
	queue := []types.Object{obj}
	for len(queue) > 0 {
		o := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, w := range oh.describe(o).succ {
			if _, done := oh.deep.Load(w); !done && !seen[w] {
				seen[w] = true
				queue = append(queue, w)
			}
		}
	}
	oh.mu.Lock()
	defer oh.mu.Unlock()
	if k, ok := oh.deep.Load(obj); ok {
		return k.(cache.Key)
	}
	oh.strong(obj)
	k, _ := oh.deep.Load(obj)
	return k.(cache.Key)
}

func objectID(o types.Object) string {
	return o.Pkg().Path() + "." + o.Name()
}

func (oh *objectHasher) strong(v types.Object) {
	oh.index[v], oh.low[v] = oh.next, oh.next
	oh.next++
	oh.stack = append(oh.stack, v)
	oh.onStack[v] = true
	for _, w := range oh.describe(v).succ {
		if _, done := oh.deep.Load(w); done {
			continue
		}
		if _, seen := oh.index[w]; !seen {
			oh.strong(w)
			if oh.onStack[w] { // otherwise its component is done and forgotten
				oh.low[v] = min(oh.low[v], oh.low[w])
			}
		} else if oh.onStack[w] {
			oh.low[v] = min(oh.low[v], oh.index[w])
		}
	}
	if oh.low[v] != oh.index[v] {
		return
	}
	var members []types.Object
	for {
		w := oh.stack[len(oh.stack)-1]
		oh.stack = oh.stack[:len(oh.stack)-1]
		oh.onStack[w] = false
		members = append(members, w)
		if w == v {
			break
		}
	}
	sort.Slice(members, func(i, j int) bool { return objectID(members[i]) < objectID(members[j]) })
	in := map[types.Object]bool{}
	for _, m := range members {
		in[m] = true
	}
	h := cache.NewHasher("scc")
	ext := map[string]cache.Key{}
	for _, m := range members {
		d := oh.describe(m)
		h.String(objectID(m)).Key(d.key)
		for _, w := range d.succ {
			if !in[w] {
				k, _ := oh.deep.Load(w)
				ext[objectID(w)] = k.(cache.Key)
			}
		}
	}
	ids := make([]string, 0, len(ext))
	for id := range ext {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		h.String(id).Key(ext[id])
	}
	scc := h.Sum()
	for _, m := range members {
		oh.deep.Store(m, cache.NewHasher("obj").Key(scc).String(objectID(m)).Sum())
		delete(oh.index, m)
		delete(oh.low, m)
		delete(oh.onStack, m)
	}
}

func (oh *objectHasher) describe(obj types.Object) objDesc {
	if d, ok := oh.descs.Load(obj); ok {
		return d.(objDesc)
	}
	var d objDesc
	qual := func(p *types.Package) string { return p.Path() }
	note := func(tn *types.TypeName) {
		p := tn.Pkg()
		if p == nil || tn == obj || tn.Parent() != p.Scope() || oh.isStd(p) {
			return
		}
		d.succ = append(d.succ, tn)
	}
	walked := &walkState{}
	var buf bytes.Buffer
	h := cache.NewHasher("objdesc")
	flush := func() {
		h.Bytes(buf.Bytes())
		buf.Reset()
	}
	writeObject(&buf, obj, qual)
	flush()
	switch obj := obj.(type) {
	case *types.Const:
		h.String(obj.Val().ExactString()).Int(int64(obj.Val().Kind()))
		walkNamed(obj.Type(), walked, note)
	case *types.TypeName:
		if alias, ok := obj.Type().(*types.Alias); ok {
			walkNamed(alias.Rhs(), walked, note)
			if tps := alias.TypeParams(); tps != nil {
				for i := range tps.Len() {
					walkNamed(tps.At(i).Constraint(), walked, note)
				}
			}
			break
		}
		types.WriteType(&buf, obj.Type().Underlying(), qual)
		flush()
		walkNamed(obj.Type().Underlying(), walked, note)
		if named, ok := obj.Type().(*types.Named); ok {
			for i := range named.NumMethods() {
				m := named.Method(i)
				writeObject(&buf, m, qual)
				flush()
				walkNamed(m.Type(), walked, note)
			}
			if tps := named.TypeParams(); tps != nil {
				for i := range tps.Len() {
					types.WriteType(&buf, tps.At(i).Constraint(), qual)
					flush()
					walkNamed(tps.At(i).Constraint(), walked, note)
				}
			}
		}
	default:
		walkNamed(obj.Type(), walked, note)
	}
	slices.SortFunc(d.succ, compareObjects)
	d.succ = slices.Compact(d.succ)
	d.key = h.Sum()
	oh.descs.Store(obj, d)
	return d
}

// compareObjects orders objects by package path and name.
func compareObjects(a, b types.Object) int {
	if c := strings.Compare(a.Pkg().Path(), b.Pkg().Path()); c != 0 {
		return c
	}
	return strings.Compare(a.Name(), b.Name())
}

// walkState remembers the type parameters a walk entered: a constraint
// can name its own parameter, the only way to cycle without passing a
// defined type.
type walkState struct{ tparams []*types.TypeParam }

// walkNamed calls note for each defined type and alias that t names,
// without looking into what they stand for.
func walkNamed(t types.Type, walked *walkState, note func(*types.TypeName)) {
	if t == nil {
		return
	}
	switch t := t.(type) {
	case *types.Named:
		note(t.Obj())
		if args := t.TypeArgs(); args != nil {
			for i := range args.Len() {
				walkNamed(args.At(i), walked, note)
			}
		}
	case *types.Alias:
		note(t.Obj())
		if args := t.TypeArgs(); args != nil {
			for i := range args.Len() {
				walkNamed(args.At(i), walked, note)
			}
		}
	case *types.Pointer:
		walkNamed(t.Elem(), walked, note)
	case *types.Slice:
		walkNamed(t.Elem(), walked, note)
	case *types.Array:
		walkNamed(t.Elem(), walked, note)
	case *types.Chan:
		walkNamed(t.Elem(), walked, note)
	case *types.Map:
		walkNamed(t.Key(), walked, note)
		walkNamed(t.Elem(), walked, note)
	case *types.Signature:
		walkNamed(t.Params(), walked, note)
		walkNamed(t.Results(), walked, note)
		if tps := t.TypeParams(); tps != nil {
			for i := range tps.Len() {
				walkNamed(tps.At(i).Constraint(), walked, note)
			}
		}
	case *types.Tuple:
		for i := range t.Len() {
			walkNamed(t.At(i).Type(), walked, note)
		}
	case *types.Struct:
		for i := range t.NumFields() {
			walkNamed(t.Field(i).Type(), walked, note)
		}
	case *types.Interface:
		for i := range t.NumExplicitMethods() {
			walkNamed(t.ExplicitMethod(i).Type(), walked, note)
		}
		for i := range t.NumEmbeddeds() {
			walkNamed(t.EmbeddedType(i), walked, note)
		}
	case *types.TypeParam:
		if slices.Contains(walked.tparams, t) {
			return
		}
		walked.tparams = append(walked.tparams, t)
		walkNamed(t.Constraint(), walked, note)
	case *types.Union:
		for i := range t.Len() {
			walkNamed(t.Term(i).Type(), walked, note)
		}
	}
}
