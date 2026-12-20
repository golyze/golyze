package staticcheck

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"golang.org/x/exp/typeparams"
	"honnef.co/go/tools/go/types/typeutil"
)

// TestPlainTypeSets checks that staticcheck's NewTypeSet and CoreType give
// for every kind of type what they gave before plain types skipped
// NormalTerms.
func TestPlainTypeSets(t *testing.T) {
	const src = `package p

type S struct{ x int }
type I interface{ M() }
type C interface{ ~int | ~string }
type B interface{ []byte | string }
type E interface{ int; string }
type A = S
type P *S
type Ch chan<- int
type M map[string]int

func F[T any, U C, V ~[]byte, W interface{ chan int | <-chan int }](T, U, V, W) {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := (&types.Config{Importer: importer.Default()}).Check("p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var typs []types.Type
	for _, name := range pkg.Scope().Names() {
		typ := pkg.Scope().Lookup(name).Type()
		typs = append(typs, typ, typ.Underlying(), types.NewPointer(typ), types.NewSlice(typ))
		if sig, ok := typ.(*types.Signature); ok {
			for v := range sig.Params().Variables() {
				typs = append(typs, v.Type())
			}
		}
		if iface, ok := typ.Underlying().(*types.Interface); ok {
			for i := range iface.NumEmbeddeds() {
				typs = append(typs, iface.EmbeddedType(i))
			}
		}
	}
	typs = append(typs, types.Typ[types.Int], types.Typ[types.UntypedNil], types.Typ[types.Invalid],
		types.NewChan(types.RecvOnly, types.Typ[types.String]))

	for _, typ := range typs {
		got, want := typeutil.NewTypeSet(typ), normalTypeSet(typ)
		if len(got.Terms) != len(want.Terms) {
			t.Errorf("NewTypeSet(%s) = %v, want %v", typ, got.Terms, want.Terms)
			continue
		}
		for i := range got.Terms {
			if got.Terms[i].Tilde() != want.Terms[i].Tilde() || got.Terms[i].Type() != want.Terms[i].Type() {
				t.Errorf("NewTypeSet(%s) = %v, want %v", typ, got.Terms, want.Terms)
			}
		}
		if got, want := typeutil.CoreType(typ), want.CoreType(); got != want {
			t.Errorf("CoreType(%s) = %v, want %v", typ, got, want)
		}
	}
}

// normalTypeSet is NewTypeSet through NormalTerms alone.
func normalTypeSet(typ types.Type) typeutil.TypeSet {
	terms, err := typeparams.NormalTerms(typ)
	if err != nil {
		return typeutil.TypeSet{}
	}
	return typeutil.TypeSet{Terms: terms}
}
