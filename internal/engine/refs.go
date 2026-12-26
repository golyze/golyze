package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"go/token"
	"go/types"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/cache"
)

// depObjects records the package-level objects of one dependency that a
// package's checked source refers to, with one hash over theirs
// (objectHasher) from when the package was computed. While the hash is
// the same, a change to the rest of the dependency's API leaves the
// package's type check as it was.
type depObjects struct {
	Pkg string // the dependency's load.Package ID
	// API is the dependency's API hash when Hash was taken: while the API
	// is that again, so are the objects, and a run that reuses the
	// dependency's entry, without its types to hash, can tell.
	API   cache.Key
	Names []string
	Hash  cache.Key
	// Seen holds the hash of the same objects under other APIs the
	// dependency had, newest first: an edit undone brings one back, and
	// the package's entry then holds or not without the types.
	Seen []apiObjects
}

// apiObjects is the hash of some objects of a dependency under one API.
type apiObjects struct{ API, Hash cache.Key }

// maxSeen bounds depObjects.Seen: an edit and its undoing need one.
const maxSeen = 3

// hashUnder returns the hash of the objects under the dependency's API
// api, if it was recorded.
func (d *depObjects) hashUnder(api cache.Key) (cache.Key, bool) {
	if d.API == api {
		return d.Hash, true
	}
	for _, s := range d.Seen {
		if s.API == api {
			return s.Hash, true
		}
	}
	return cache.Key{}, false
}

// moveTo records hash as the objects' hash under api, keeping the one it
// replaces in Seen.
func (d *depObjects) moveTo(api, hash cache.Key) {
	if d.API != api {
		seen := []apiObjects{{d.API, d.Hash}}
		for _, s := range d.Seen {
			if s.API != api && len(seen) < maxSeen {
				seen = append(seen, s)
			}
		}
		d.Seen = seen
	}
	d.API, d.Hash = api, hash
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
// and copying bytes costs it less than decoding the lists. A gob encoder
// per package cost a cold run more than the rest of the encoding.
func encodeRefs(rs *refSet) []byte {
	var b []byte
	str := func(s string) {
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	b = binary.AppendUvarint(b, uint64(len(rs.Deps)))
	for _, d := range rs.Deps {
		str(d.Pkg)
		b = append(b, d.API[:]...)
		b = append(b, d.Hash[:]...)
		b = binary.AppendUvarint(b, uint64(len(d.Seen)))
		for _, s := range d.Seen {
			b = append(b, s.API[:]...)
			b = append(b, s.Hash[:]...)
		}
		b = binary.AppendUvarint(b, uint64(len(d.Names)))
		for _, n := range d.Names {
			str(n)
		}
	}
	b = binary.AppendUvarint(b, uint64(len(rs.Dot)))
	for _, d := range rs.Dot {
		str(d)
	}
	return b
}

func decodeRefs(b []byte) *refSet {
	if len(b) == 0 {
		return nil
	}
	bad := false
	num := func() int {
		n, k := binary.Uvarint(b)
		if k <= 0 || n > uint64(len(b)) {
			bad = true
			return 0
		}
		b = b[k:]
		return int(n)
	}
	str := func() string {
		n := num()
		if bad || n > len(b) {
			bad = true
			return ""
		}
		s := string(b[:n])
		b = b[n:]
		return s
	}
	var rs refSet
	for range num() {
		d := depObjects{Pkg: str()}
		if bad || len(b) < len(d.API)+len(d.Hash) {
			return nil
		}
		copy(d.API[:], b)
		b = b[len(d.API):]
		copy(d.Hash[:], b)
		b = b[len(d.Hash):]
		for range num() {
			var s apiObjects
			if bad || len(b) < len(s.API)+len(s.Hash) {
				return nil
			}
			copy(s.API[:], b)
			copy(s.Hash[:], b[len(s.API):])
			b = b[len(s.API)+len(s.Hash):]
			d.Seen = append(d.Seen, s)
		}
		for range num() {
			d.Names = append(d.Names, str())
		}
		rs.Deps = append(rs.Deps, d)
	}
	for range num() {
		rs.Dot = append(rs.Dot, str())
	}
	if bad || len(b) != 0 {
		return nil
	}
	return &rs
}

// objectsHasher starts the hash of some objects of pkg. The package's name
// is in it: an importer names the objects through it.
func objectsHasher(pkg *types.Package) *cache.Hasher {
	return cache.NewHasher("objects").String(pkg.Name())
}

// hashObjects hashes the objects of names in pkg, or reports that one is
// missing.
func (oh *objectHasher) hashObjects(pkg *types.Package, names []string) (cache.Key, bool) {
	h := objectsHasher(pkg)
	for _, n := range names {
		obj := pkg.Scope().Lookup(n)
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
// The hash of each object also covers the facts of its package: an importer
// that reaches e.X through d alone records nothing about e, though an
// analyzer reads the facts on e.X's methods there (a deprecated one).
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
	// fixed returns, by path, the API hash of a frozen package (see
	// frozenAPIs): its objects are hashed by it, without describing them.
	// Nil means none is frozen.
	fixed func(path string) (cache.Key, bool)
	// facts returns the digest of a package's facts, which must be final
	// when hash is called on an object that reaches the package. Nil
	// leaves facts out.
	facts func(*types.Package) cache.Key
	// place describes the declaration of an object for a Go rule that asks
	// where it is (see declarations). Nil leaves it out. It is not asked about
	// the standard library, whose shipped types name files of the machine that
	// built them: a run from source would hash other comments. The toolchain in
	// the key of every entry (buildKey) covers a change there.
	place func([]byte, token.Pos) []byte
	descs sync.Map // types.Object → objDesc
	deep  sync.Map // types.Object → cache.Key
	// prepared holds the objects whose description, and that of all they
	// reach, is done or under way.
	prepared sync.Map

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
	if k, ok := oh.frozen(obj.Pkg().Path()); ok {
		return cache.NewHasher("fixed").Key(k).String(obj.Name()).Sum()
	}
	if k, ok := oh.deep.Load(obj); ok {
		return k.(cache.Key)
	}
	// An object whose successors are all hashed is a component of its
	// own, unless it names itself: no lock is needed to hash it.
	if d := oh.describe(obj); !slices.Contains(d.succ, obj) {
		if k, ok := oh.single(obj, d); ok {
			k, _ := oh.deep.LoadOrStore(obj, k)
			return k.(cache.Key)
		}
	}
	// Describe what obj reaches before taking the lock.
	oh.prepare(obj)
	oh.mu.Lock()
	defer oh.mu.Unlock()
	if k, ok := oh.deep.Load(obj); ok {
		return k.(cache.Key)
	}
	oh.strong(obj)
	k, _ := oh.deep.Load(obj)
	return k.(cache.Key)
}

// prepare describes obj and what it reaches, most of the work of hashing
// it, and needs no facts.
func (oh *objectHasher) prepare(obj types.Object) {
	queue := []types.Object{obj}
	for len(queue) > 0 {
		o := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if _, done := oh.prepared.LoadOrStore(o, true); !done {
			queue = append(queue, oh.describe(o).succ...)
		}
	}
}

// single hashes an object that is a component of its own, from its
// successors' hashes, or reports that one of them has none yet.
func (oh *objectHasher) single(v types.Object, d objDesc) (cache.Key, bool) {
	b := make([]byte, 0, 64+len(d.succ)*32)
	b = append(b, objectID(v)...)
	b = append(b, 0)
	b = append(b, d.key[:]...)
	b = oh.appendFacts(b, v)
	for _, w := range d.succ {
		k, ok := oh.deep.Load(w)
		if !ok {
			return cache.Key{}, false
		}
		key := k.(cache.Key)
		b = append(b, key[:]...)
	}
	return cache.Key(sha256.Sum256(b)), true
}

func (oh *objectHasher) appendFacts(b []byte, obj types.Object) []byte {
	if oh.facts == nil {
		return b
	}
	k := oh.facts(obj.Pkg())
	return append(b, k[:]...)
}

func (oh *objectHasher) frozen(path string) (cache.Key, bool) {
	if oh.fixed == nil {
		return cache.Key{}, false
	}
	return oh.fixed(path)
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
	if top := oh.stack[len(oh.stack)-1]; top == v {
		// Most components are one object that does not name itself.
		d := oh.describe(v)
		if !slices.Contains(d.succ, v) {
			oh.stack = oh.stack[:len(oh.stack)-1]
			delete(oh.index, v)
			delete(oh.low, v)
			delete(oh.onStack, v)
			k, _ := oh.single(v, d)
			oh.deep.Store(v, k)
			return
		}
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
		if oh.facts != nil {
			h.Key(oh.facts(m.Pkg()))
		}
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
	e := encoders.Get().(*typeEncoder)
	e.reset(oh, func(tn *types.TypeName) {
		p := tn.Pkg()
		if k, ok := oh.frozen(p.Path()); ok {
			e.buf = append(e.buf, k[:]...)
			return
		}
		if tn != obj && !oh.isStd(p) {
			d.succ = append(d.succ, tn)
		}
	})
	e.object(obj)
	d.key = sha256.Sum256(e.buf)
	encoders.Put(e)
	slices.SortFunc(d.succ, compareObjects)
	d.succ = slices.Compact(d.succ)
	oh.descs.Store(obj, d)
	return d
}

var encoders = sync.Pool{New: func() any { return new(typeEncoder) }}

// typeEncoder writes a declaration's types as bytes, to hash. A defined
// type or alias of package level is written by package path and name, and
// passed to note; the hasher adds what it stands for. Formatting the
// types as text (types.WriteType) made most of a cold run's cost of
// hashing.
type typeEncoder struct {
	buf   []byte
	oh    *objectHasher // its place and isStd
	note  func(*types.TypeName)
	local []*types.Named // local defined types being written, which can recur
}

func (e *typeEncoder) reset(oh *objectHasher, note func(*types.TypeName)) {
	e.buf, e.oh, e.note, e.local = e.buf[:0], oh, note, e.local[:0]
}

// places reports whether to write where obj is declared.
func (e *typeEncoder) places(obj types.Object) bool {
	return e.oh.place != nil && (obj.Pkg() == nil || !e.oh.isStd(obj.Pkg()))
}

// name writes the name of an object, and where it is declared.
func (e *typeEncoder) name(obj types.Object) {
	e.str(obj.Name())
	if e.places(obj) {
		e.buf = e.oh.place(e.buf, obj.Pos())
	}
}

func (e *typeEncoder) tag(b byte) { e.buf = append(e.buf, b) }

func (e *typeEncoder) num(n int) { e.buf = binary.AppendVarint(e.buf, int64(n)) }

func (e *typeEncoder) str(s string) {
	e.num(len(s))
	e.buf = append(e.buf, s...)
}

// object writes a package-level object, or a method, with its name.
func (e *typeEncoder) object(obj types.Object) {
	e.name(obj)
	switch obj := obj.(type) {
	case *types.Func:
		e.tag('f')
		sig := obj.Signature()
		if recv := sig.Recv(); recv != nil {
			e.typ(recv.Type())
		}
		e.signature(sig)
	case *types.Var:
		e.tag('v')
		e.typ(obj.Type())
	case *types.Const:
		e.tag('c')
		e.typ(obj.Type())
		e.num(int(obj.Val().Kind()))
		e.str(obj.Val().ExactString())
	case *types.TypeName:
		switch t := obj.Type().(type) {
		case *types.Alias:
			e.tag('a')
			e.typeParams(t.TypeParams())
			e.typ(t.Rhs())
		case *types.Named:
			e.tag('t')
			e.typeParams(t.TypeParams())
			e.typ(t.Underlying())
			e.num(t.NumMethods())
			for method := range t.Methods() {
				e.object(method)
			}
		default: // a basic type's name, as in unsafe
			e.tag('b')
			e.typ(t)
		}
	default:
		e.tag('o')
		e.str(obj.String())
	}
}

func (e *typeEncoder) typeParams(tps *types.TypeParamList) {
	e.num(tps.Len())
	for tparam := range tps.TypeParams() {
		e.name(tparam.Obj())
		e.typ(tparam.Constraint())
	}
}

func (e *typeEncoder) signature(sig *types.Signature) {
	e.typeParams(sig.TypeParams())
	e.tuple(sig.Params())
	e.tuple(sig.Results())
	if sig.Variadic() {
		e.tag(1)
	} else {
		e.tag(0)
	}
}

// tuple writes the names too: a message that prints a signature has them,
// and a rule can go by them.
func (e *typeEncoder) tuple(t *types.Tuple) {
	e.num(t.Len())
	for i := range t.Len() {
		v := t.At(i)
		if i == 0 {
			e.name(v)
		} else {
			// Its distance from the one before places it as well, for less.
			e.str(v.Name())
			if e.places(v) {
				e.num(int(v.Pos() - t.At(i-1).Pos()))
			}
		}
		e.typ(v.Type())
	}
}

func (e *typeEncoder) typeArgs(args *types.TypeList) {
	e.num(args.Len())
	for t := range args.Types() {
		e.typ(t)
	}
}

func (e *typeEncoder) ref(tn *types.TypeName) {
	// Messages print a type with its package's name.
	if p := tn.Pkg(); p != nil {
		e.str(p.Path())
		e.str(p.Name())
	} else {
		e.str("")
	}
	e.str(tn.Name())
}

func (e *typeEncoder) typ(t types.Type) {
	switch t := t.(type) {
	case nil:
		e.tag(0)
	case *types.Basic:
		e.tag(1)
		e.num(int(t.Kind()))
	case *types.Named:
		tn := t.Obj()
		e.tag(2)
		e.ref(tn)
		e.typeArgs(t.TypeArgs())
		if p := tn.Pkg(); p == nil || tn.Parent() == p.Scope() {
			if p != nil {
				e.note(tn)
			}
			return
		}
		// A type declared in a function: nothing hashes it but this.
		if slices.Contains(e.local, t.Origin()) {
			return
		}
		e.local = append(e.local, t.Origin())
		e.typ(t.Underlying())
	case *types.Alias:
		tn := t.Obj()
		if p := tn.Pkg(); p == nil || tn.Parent() != p.Scope() {
			e.typ(types.Unalias(t))
			return
		}
		e.tag(3)
		e.ref(tn)
		e.typeArgs(t.TypeArgs())
		e.note(tn)
	case *types.Pointer:
		e.tag(4)
		e.typ(t.Elem())
	case *types.Slice:
		e.tag(5)
		e.typ(t.Elem())
	case *types.Array:
		e.tag(6)
		e.num(int(t.Len()))
		e.typ(t.Elem())
	case *types.Chan:
		e.tag(7)
		e.num(int(t.Dir()))
		e.typ(t.Elem())
	case *types.Map:
		e.tag(8)
		e.typ(t.Key())
		e.typ(t.Elem())
	case *types.Signature:
		e.tag(9)
		e.signature(t)
	case *types.Tuple:
		e.tag(10)
		e.tuple(t)
	case *types.Struct:
		e.tag(11)
		e.num(t.NumFields())
		for i := range t.NumFields() {
			f := t.Field(i)
			e.name(f)
			if f.Embedded() {
				e.tag(1)
			} else {
				e.tag(0)
			}
			e.str(t.Tag(i))
			e.typ(f.Type())
		}
	case *types.Interface:
		e.tag(12)
		e.num(t.NumExplicitMethods())
		for m := range t.ExplicitMethods() {
			e.name(m)
			e.signature(m.Signature())
		}
		e.num(t.NumEmbeddeds())
		for etyp := range t.EmbeddedTypes() {
			e.typ(etyp)
		}
		// [T int|string] prints without the interface around it.
		if t.IsImplicit() {
			e.tag(1)
		} else {
			e.tag(0)
		}
	case *types.TypeParam:
		e.tag(13)
		e.num(t.Index())
		e.str(t.Obj().Name())
	case *types.Union:
		e.tag(14)
		e.num(t.Len())
		for term := range t.Terms() {
			if term.Tilde() {
				e.tag(1)
			} else {
				e.tag(0)
			}
			e.typ(term.Type())
		}
	default:
		e.tag(15)
		e.str(t.String())
	}
}

// compareObjects orders objects by package path and name.
func compareObjects(a, b types.Object) int {
	if c := strings.Compare(a.Pkg().Path(), b.Pkg().Path()); c != 0 {
		return c
	}
	return strings.Compare(a.Name(), b.Name())
}
