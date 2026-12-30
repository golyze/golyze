package driver

import (
	"bytes"
	"encoding/gob"
	"errors"
	"go/token"
	"go/types"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"weak"

	"golang.org/x/tools/go/analysis"
)

type inner struct{ S string }

// own encodes itself through a pointer receiver, val through a value, and
// neither can be asked to while empty.
type own struct{ p *string }

func (o *own) GobEncode() ([]byte, error) { return []byte(*o.p), nil }
func (o *own) GobDecode(b []byte) error   { s := string(b); o.p = &s; return nil }

type val struct{ p *string }

func (v val) MarshalBinary() ([]byte, error)  { return []byte(*v.p), nil }
func (v *val) UnmarshalBinary(b []byte) error { s := string(b); v.p = &s; return nil }

type wideFact struct {
	B     bool
	I     int8
	U     uint
	F     float32
	C     complex64
	S     string
	Bytes []byte
	Arr   [2]inner
	Slice []*inner
	Map   map[string][]int
	Any   any
	Ptr   **int
	Own   own
	Val   val
	Fn    func()
	Ch    *chan int
	lost  string
}

func (*wideFact) AFact() {}

// TestAppendFact checks the digested form of a fact against gob: it changes
// with everything gob sends, and not with what gob leaves out or the order
// it writes a map in.
func TestAppendFact(t *testing.T) {
	gob.Register(inner{})
	digest := func(t *testing.T, f *wideFact) []byte {
		t.Helper()
		if err := gob.NewEncoder(new(bytes.Buffer)).Encode(f); err != nil {
			t.Fatalf("gob: %v", err)
		}
		b, err := appendFact(nil, f)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	x, y, one := "x", "y", 1
	p1 := &one
	base := func() *wideFact {
		m := map[string][]int{}
		for _, k := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			m[k] = []int{1, 2}
		}
		return &wideFact{S: "s", Slice: []*inner{{"1"}, {"2"}}, Map: m, Own: own{&x}, Any: inner{"i"}}
	}
	want := digest(t, base())
	for range 20 {
		if !bytes.Equal(digest(t, base()), want) {
			t.Fatal("the same fact gives two forms")
		}
	}
	type change struct {
		name string
		do   func(f *wideFact)
	}
	seen := [][]byte{want}
	for _, c := range []change{
		{"bool", func(f *wideFact) { f.B = true }},
		{"int", func(f *wideFact) { f.I = -1 }},
		{"uint", func(f *wideFact) { f.U = 1 }},
		{"float", func(f *wideFact) { f.F = 0.5 }},
		{"complex", func(f *wideFact) { f.C = 1i }},
		{"string", func(f *wideFact) { f.S = "t" }},
		{"bytes", func(f *wideFact) { f.Bytes = []byte{0} }},
		{"array", func(f *wideFact) { f.Arr[1].S = "z" }},
		{"slice element", func(f *wideFact) { f.Slice[1].S = "3" }},
		{"slice order", func(f *wideFact) { slices.Reverse(f.Slice) }},
		{"slice length", func(f *wideFact) { f.Slice = f.Slice[:1] }},
		{"map value", func(f *wideFact) { f.Map["a"][1] = 3 }},
		{"map key", func(f *wideFact) { f.Map["i"] = f.Map["a"]; delete(f.Map, "a") }},
		{"nil map", func(f *wideFact) { f.Map = nil }},
		{"empty map", func(f *wideFact) { f.Map = map[string][]int{} }},
		{"interface type", func(f *wideFact) { f.Any = "i" }},
		{"interface value", func(f *wideFact) { f.Any = inner{"j"} }},
		{"nil interface", func(f *wideFact) { f.Any = nil }},
		{"pointer", func(f *wideFact) { f.Ptr = &p1 }},
		{"GobEncode", func(f *wideFact) { f.Own.p = &y }},
		{"MarshalBinary", func(f *wideFact) { f.Val.p = &y }},
	} {
		f := base()
		c.do(f)
		got := digest(t, f)
		if slices.ContainsFunc(seen, func(b []byte) bool { return bytes.Equal(b, got) }) {
			t.Errorf("%s: the change does not show", c.name)
		}
		seen = append(seen, got)
	}
	f := base()
	ch := make(chan int)
	f.lost, f.Fn, f.Ch = "lost", func() {}, &ch
	if !bytes.Equal(digest(t, f), want) {
		t.Error("what gob does not send changes the form")
	}
}

type panicFact struct{ N int }

func (*panicFact) AFact()                     {}
func (*panicFact) GobEncode() ([]byte, error) { panic("no") }
func (*panicFact) GobDecode([]byte) error     { return errors.New("no") }

// TestEncodeListPanic checks that a fact whose own encoding panics is an
// error that names the analyzer.
func TestEncodeListPanic(t *testing.T) {
	registerFacts([]*analysis.Analyzer{{Name: "p", FactTypes: []analysis.Fact{(*panicFact)(nil)}}})
	_, _, err := encodeList([]gobFact{{"p", "", &panicFact{1}}}, nil)
	const want = "p: encoding a fact of type *driver.panicFact (facts must be encodable with encoding/gob): panic: no"
	if err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

type innerFact struct{ N int }

func (*innerFact) AFact() {}

// TestSharedFactsStandAlone checks that a fact which is a field of something large does
// not keep all of it once the analyzer that exported it is done.
func TestSharedFactsStandAlone(t *testing.T) {
	type large struct {
		fact innerFact
		_    [1 << 16]byte
	}
	a := &analysis.Analyzer{Name: "inner", FactTypes: []analysis.Fact{(*innerFact)(nil)}}
	n := &node{facts: map[*analysis.Analyzer]*exports{a: newExports()}}
	obj := types.NewVar(token.NoPos, types.NewPackage("p", "p"), "V", types.Typ[types.Int])
	typ := reflect.TypeFor[*innerFact]()
	export := func() [2]weak.Pointer[large] {
		x, y := &large{fact: innerFact{1}}, &large{fact: innerFact{2}}
		n.facts[a].own.obj[objKey{obj, typ}] = &x.fact
		n.facts[a].own.pkg[typ] = &y.fact
		return [2]weak.Pointer[large]{weak.Make(x), weak.Make(y)}
	}
	held := export()
	n.share(a)
	runtime.GC()
	for i, p := range held {
		if p.Value() != nil {
			t.Errorf("fact %d keeps what it is a field of", i)
		}
	}
	own := n.facts[a].own
	if got := own.obj[objKey{obj, typ}].(*innerFact).N; got != 1 {
		t.Errorf("the fact about V is %d, not 1", got)
	}
	if got := own.pkg[typ].(*innerFact).N; got != 2 {
		t.Errorf("the fact about the package is %d, not 2", got)
	}
}
