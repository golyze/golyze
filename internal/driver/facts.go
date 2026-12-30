package driver

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/gob"
	"fmt"
	"go/types"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/objectpath"

	"github.com/golyze/golyze/internal/load"
)

// factSet holds facts of one analyzer about one package.
type factSet struct {
	obj map[objKey]analysis.Fact
	pkg map[reflect.Type]analysis.Fact
}

func newFactSet() factSet {
	return factSet{obj: map[objKey]analysis.Fact{}, pkg: map[reflect.Type]analysis.Fact{}}
}

// exports is what one analyzer exported about one package.
type exports struct {
	// own is what the analyzer reads back while it runs on the package.
	own factSet
	// shared is what it reads on the packages that import this one: own
	// itself for an analyzer golyze knows, whose facts lose nothing when
	// encoded, and otherwise what is left of own once encoded and decoded,
	// as a run that takes the package from the cache reads it.
	shared *factSet
	// data and content are shared's encoded form and what its digest
	// covers, when shared is not own.
	data, content []byte
	err           error
}

func newExports() *exports {
	e := &exports{own: newFactSet()}
	e.shared = &e.own
	return e
}

// gobFact is one serialized fact. Facts on objects other packages cannot
// name (objectpath has no path for them) are dropped, as go vet drops them:
// no importer can ask for them.
type gobFact struct {
	Analyzer string
	Object   objectpath.Path // empty for a package fact
	Fact     analysis.Fact
}

var registered sync.Map

// RegisterFacts registers the fact types of analyzers and what they
// require, for facts bundles written by a run of other analyzers.
func RegisterFacts(analyzers []*analysis.Analyzer) {
	registerFacts(FactAnalyzers(analyzers))
}

// registerFacts registers the fact types of analyzers with gob, as
// unitchecker does.
func registerFacts(analyzers []*analysis.Analyzer) {
	for _, a := range analyzers {
		for _, f := range a.FactTypes {
			if _, dup := registered.LoadOrStore(reflect.TypeOf(f), true); !dup {
				registerFact(f)
			}
		}
	}
}

// registerFact registers one fact type. gob names a pointer type by its
// package's name, not its path, and panics when two types share a name, as
// do those of golyze's printf and of the x/tools one a Go rule may import.
// The later one gets its whole path. A type that cannot be registered at
// all fails when a fact of it is encoded, which names the analyzer.
func registerFact(f analysis.Fact) {
	if caught(func() error { gob.Register(f); return nil }) == nil {
		return
	}
	t := reflect.TypeOf(f)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	_ = caught(func() error { gob.RegisterName("*"+t.PkgPath()+"."+t.Name(), f); return nil })
}

// caught runs f and returns its panic as an error. gob passes on what a
// fact's own GobEncode or GobDecode panics with.
func caught(f func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return f()
}

// fixFactTypeIDs makes gob number the fact types of analyzers now, in a
// fixed order. gob numbers a type when a process first encodes it and
// writes the number into the stream, so facts encoded as packages finish,
// in an order that changes between runs, would otherwise change bytes. A
// type whose empty value cannot be encoded is numbered with its first fact.
func fixFactTypeIDs(analyzers []*analysis.Analyzer) {
	sorted := slices.SortedStableFunc(slices.Values(analyzers), func(a, b *analysis.Analyzer) int { return strings.Compare(a.Name, b.Name) })
	for _, a := range sorted {
		for _, f := range a.FactTypes {
			t := reflect.TypeOf(f)
			v := reflect.Zero(t)
			if t.Kind() == reflect.Pointer {
				v = reflect.New(t.Elem())
			}
			fact, _ := v.Interface().(analysis.Fact)
			_ = caught(func() error { return gob.NewEncoder(io.Discard).Encode([]gobFact{{a.Name, "", fact}}) })
		}
	}
}

// list returns the facts of the set that importers can ask for, in a fixed
// order, with the key each is found by.
func (s factSet) list(a *analysis.Analyzer, enc *objectpath.Encoder) ([]gobFact, []objKey) {
	type entry struct {
		gobFact
		key objKey
	}
	var all []entry
	for k, f := range s.obj {
		path, err := enc.For(k.obj)
		if err != nil {
			continue
		}
		all = append(all, entry{gobFact{a.Name, path, f}, k})
	}
	for t, f := range s.pkg {
		all = append(all, entry{gobFact{a.Name, "", f}, objKey{nil, t}})
	}
	slices.SortFunc(all, func(x, y entry) int {
		return cmp.Or(cmp.Compare(x.Object, y.Object), strings.Compare(x.key.t.String(), y.key.t.String()))
	})
	facts, keys := make([]gobFact, len(all)), make([]objKey, len(all))
	for i, e := range all {
		facts[i], keys[i] = e.gobFact, e.key
	}
	return facts, keys
}

// encodeList encodes facts as one gob stream, and returns what their digest covers. An
// error names the first fact that has one.
func encodeList(facts []gobFact) (data, content []byte, err error) {
	if data, err = encodeStream(facts); err != nil {
		return nil, nil, err
	}
	for _, gf := range facts {
		if content, err = appendContent(content, gf); err != nil {
			return nil, nil, factError(gf, "encoding", err)
		}
	}
	return data, content, nil
}

func encodeStream(facts []gobFact) ([]byte, error) {
	var buf bytes.Buffer
	if err := caught(func() error { return gob.NewEncoder(&buf).Encode(facts) }); err != nil {
		for _, gf := range facts {
			if err := caught(func() error { return gob.NewEncoder(io.Discard).Encode([]gobFact{gf}) }); err != nil {
				return nil, factError(gf, "encoding", err)
			}
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

// appendContent appends what the digest of a package's facts covers of one.
func appendContent(b []byte, gf gobFact) ([]byte, error) {
	b = appendString(b, gf.Analyzer)
	b = appendString(b, string(gf.Object))
	b = appendString(b, reflect.TypeOf(gf.Fact).String())
	return appendFact(b, gf.Fact)
}

func factError(gf gobFact, doing string, err error) error {
	return fmt.Errorf("%s: %s a fact of type %T (facts must be encodable with encoding/gob): %w", gf.Analyzer, doing, gf.Fact, err)
}

// decodeList decodes one gob stream of facts.
func decodeList(r *bytes.Reader) ([]gobFact, error) {
	var in []gobFact
	err := caught(func() error { return gob.NewDecoder(r).Decode(&in) })
	return in, err
}

// detach replaces each fact with a copy of the value that it points to. A fact
// can point into something larger, which it would keep until the run ends:
// contextcheck exports a field of what it holds the pass and the SSA form in.
func (s factSet) detach() {
	for k, f := range s.obj {
		s.obj[k] = detached(f)
	}
	for t, f := range s.pkg {
		s.pkg[t] = detached(f)
	}
}

func detached(f analysis.Fact) analysis.Fact {
	v := reflect.ValueOf(f)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return f
	}
	c := reflect.New(v.Type().Elem())
	c.Elem().Set(v.Elem())
	return c.Interface().(analysis.Fact)
}

// share sets what importers read of the facts a exported about n, once its
// run on n is over.
func (n *node) share(a *analysis.Analyzer) {
	e := n.facts[a]
	if e == nil {
		return
	}
	e.own.detach()
	if KnownFacts(a) {
		return
	}
	shared := newFactSet()
	e.shared = &shared
	var enc objectpath.Encoder
	facts, keys := e.own.list(a, &enc)
	if len(facts) == 0 {
		return
	}
	data, content, err := encodeList(facts)
	if err == nil {
		var decoded []gobFact
		if decoded, err = decodeList(bytes.NewReader(data)); err != nil {
			err = fmt.Errorf("%s: decoding its facts: %w", a.Name, err)
		}
		for i, gf := range decoded {
			if k := keys[i]; k.obj == nil {
				shared.pkg[k.t] = gf.Fact
			} else {
				shared.obj[k] = gf.Fact
			}
		}
	}
	if err != nil {
		e.err = err
		return
	}
	e.data, e.content = data, content
}

// encodeFacts serializes the facts the analyzers of n.run exported, and
// digests them, leaving out those that failed to encode (exports.err). The
// result is one gob stream for the analyzers golyze knows and one for each
// other analyzer. gob writes maps in random order and numbers types in the
// order a process first meets them, so the digest covers the values gob
// sends (appendFact) and not the bytes. It leaves out those that only an importer reads
// that refers to their object: these have digests of their own.
func encodeFacts(n *node) ([]byte, [32]byte, []ObjectFacts, error) {
	fail := func(err error) ([]byte, [32]byte, []ObjectFacts, error) {
		return nil, [32]byte{}, nil, fmt.Errorf("%s: %w", n.unit.Pkg.ID, err)
	}
	var all []gobFact
	var data, content []byte
	var enc objectpath.Encoder
	var known, others []*analysis.Analyzer
	for _, a := range n.takes() {
		n.take(a)
	}
	for _, a := range append(slices.Clip(n.run), n.takes()...) {
		if e := n.facts[a]; e != nil && KnownFacts(a) {
			known = append(known, a)
		} else if e != nil && len(e.data) > 0 {
			others = append(others, a)
		}
	}
	slices.SortStableFunc(known, func(a, b *analysis.Analyzer) int { return strings.Compare(a.Name, b.Name) })
	byObject := objectDigests{pkg: n.unit.Types, listsPure: n.listsPure, content: map[string][]byte{}}
	for _, a := range known {
		facts, keys := n.facts[a].own.list(a, &enc)
		all = append(all, facts...)
		if hasEntries(a) {
			if err := byObject.takeEntries(a, facts); err != nil {
				return fail(err)
			}
			continue
		}
		for i, gf := range facts {
			taken, err := byObject.take(a, gf, keys[i].obj)
			if err == nil && !taken {
				content, err = appendContent(content, gf)
			}
			if err != nil {
				return fail(factError(gf, "encoding", err))
			}
		}
	}
	if len(all) > 0 {
		var err error
		if data, err = encodeStream(all); err != nil {
			return fail(err)
		}
	}
	slices.SortFunc(others, func(a, b *analysis.Analyzer) int {
		return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(factType(a), factType(b)))
	})
	for _, a := range others {
		data = append(data, n.facts[a].data...)
		content = append(content, n.facts[a].content...)
	}
	if len(content) == 0 {
		return data, [32]byte{}, byObject.digests(), nil
	}
	return data, sha256.Sum256(content), byObject.digests(), nil
}

// factObjects returns the objects that the facts are about, without those of
// the analyzers of KnownFacts.
func (n *node) factObjects() []types.Object {
	var out []types.Object
	for _, a := range n.run {
		if e := n.facts[a]; e != nil && !KnownFacts(a) {
			for k := range e.shared.obj {
				out = append(out, k.obj)
			}
		}
	}
	return out
}

// factOwner finds the analyzer of an encoded fact. A name alone can be that
// of two analyzers: a check's requirement and a repository's Go rule.
type factOwner struct {
	analyzer string
	fact     reflect.Type
}

// decodeFacts fills the facts of the analyzers in owners that do not run on n
// from encodeFacts output: what golyze ships, and what Options.Facts gave.
func (n *node) decodeFacts(owners map[factOwner]*analysis.Analyzer) error {
	decode := func(data []byte, shipped bool) error {
		for r := bytes.NewReader(data); r.Len() > 0; {
			// A decoder reads no further than its stream, as r is a ByteReader.
			in, err := decodeList(r)
			if err != nil {
				return fmt.Errorf("decoding facts of %s: %w", n.unit.Pkg.ID, err)
			}
			for _, gf := range in {
				names := []string{gf.Analyzer}
				if shipped {
					// Every analyzer ran on the whole standard library, where an
					// original and its copy therefore find the same.
					names = append(names, gf.Analyzer+exactSuffix)
				}
				for _, name := range names {
					if err := n.setFact(owners[factOwner{name, reflect.TypeOf(gf.Fact)}], gf); err != nil {
						return err
					}
				}
			}
		}
		return nil
	}
	shipped, given := n.shipped, n.given
	n.shipped, n.given = nil, nil
	if err := decode(shipped, true); err != nil {
		return err
	}
	return decode(given, false)
}

// setFact gives a, unless it runs on n itself, a decoded fact about n.
func (n *node) setFact(a *analysis.Analyzer, gf gobFact) error {
	e, t := n.facts[a], reflect.TypeOf(gf.Fact)
	if e == nil || slices.Contains(n.run, a) {
		return nil
	}
	if gf.Object == "" {
		e.own.pkg[t] = gf.Fact
		return nil
	}
	obj, err := objectpath.Object(n.unit.Types, gf.Object)
	if err != nil && (n.fromExport || n.stored) {
		// Export data holds only what importers can reach, so a fact about
		// anything else has no reader.
		return nil
	}
	if err != nil {
		// The bundle came from different sources than were checked: refuse it
		// rather than run with partial facts.
		return fmt.Errorf("facts of %s: %s: %w", n.unit.Pkg.ID, gf.Object, err)
	}
	e.own.obj[objKey{obj, t}] = gf.Fact
	return nil
}

// factErrors returns, for each analyzer whose facts could not be encoded or
// decoded, the first error in order: they mostly fail on every package.
func factErrors(order []*load.Package, nodes map[*load.Package]*node) []error {
	var out []error
	seen := map[*analysis.Analyzer]bool{}
	for _, p := range order {
		n := nodes[p]
		for _, a := range n.run {
			if e := n.facts[a]; e != nil && e.err != nil && !seen[a] {
				seen[a] = true
				out = append(out, fmt.Errorf("%s: %w", p.ID, e.err))
			}
		}
	}
	return out
}

// hasFactError reports whether some of n's facts could not be encoded.
func (n *node) hasFactError() bool {
	for _, e := range n.facts {
		if e.err != nil {
			return true
		}
	}
	return false
}
