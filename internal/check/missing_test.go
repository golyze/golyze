package check

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

// TestInvalid looks at types that refer to themselves, some of which
// go/types reports as an error and still hands to importers.
func TestInvalid(t *testing.T) {
	const src = `package p

type (
	List           []List
	Pair[A, B any] struct{ A A; B B }
	Grow[P any]    []Grow[*P]
	GrowX[P any]   map[string]struct{ X X; Next GrowX[*P] }
	A              []B
	B              map[X]A
	Self[T Self[T]] interface{ Less(T) bool }
	Loop           struct{ Loop }
)

var (
	list    List
	pair    Pair[int, Grow[int]]
	pairX   Pair[int, []X]
	grow    Grow[int]
	growX   GrowX[int]
	a       A
	b       B
	fn      func(Loop) error
	fnX     func(...X)
	inline  interface{ M() X }
)

func self[T Self[T]](T) {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	conf := types.Config{Error: func(error) {}}
	pkg, _ := conf.Check("p", fset, []*ast.File{f}, nil)
	for name, want := range map[string]bool{
		"list": false, "pair": false, "grow": false, "self": false,
		"pairX": true, "fn": true, "growX": true, "a": true, "b": true, "fnX": true, "inline": true,
	} {
		if got := invalid(pkg.Scope().Lookup(name).Type(), visited{}); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

// TestQuotedUnknownSize has a type error that quotes the text which checkSizes
// puts in the place of a function of unsafe.
func TestQuotedUnknownSize(t *testing.T) {
	const src = `package p

import "unsafe"

const Size = unsafe.Sizeof(0)

var X int = "unknown size"
`
	want := []string{`cannot use "unknown size" (untyped string constant) as int value in variable declaration`}
	for name, lost := range map[string]bool{"no cgo failure": false, "cgo failed on an import": true} {
		t.Run(name, func(t *testing.T) {
			o := Options{Fset: token.NewFileSet(), Sizes: types.SizesFor("gc", "amd64")}
			f, err := parser.ParseFile(o.Fset, "p.go", src, 0)
			if err != nil {
				t.Fatal(err)
			}
			u := &Unit{Pkg: &load.Package{PkgPath: "p", Name: "p"}, Mode: ModeFull, Files: []*ast.File{f}, DepCgoErrors: lost}
			TypeCheck(o, u, func(string) *types.Package { return nil })
			var got []string
			for _, e := range u.TypeErrors {
				got = append(got, e.Msg)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}
