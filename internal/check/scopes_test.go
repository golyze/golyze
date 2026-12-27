package check

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// TestDropLocals checks that nothing declared in a function is left in the scopes of
// a package, and that a package that imports it checks as before.
func TestDropLocals(t *testing.T) {
	if scopeFields == nil {
		t.Fatal("go/types.Scope has other fields: update scopeFields for this version of Go")
	}
	const src = `package p

import "fmt"

type T[E any] struct{ F E }

func (t *T[E]) M(x E) (y E) {
	local := x
	if true {
		inner := local
		return inner
	}
	return local
}

func F(a int, b ...string) (n int, err error) {
	f := func(c int) int { d := c; return d }
	return f(a), fmt.Errorf("%v", b)
}

var V = func() int { e := 1; return e }()
`
	fset := token.NewFileSet()
	std := importer.ForCompiler(fset, "source", nil)
	check := func(path, src string, imp types.Importer) (*types.Package, error) {
		f, err := parser.ParseFile(fset, path+".go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		return (&types.Config{Importer: imp}).Check(path, fset, []*ast.File{f}, nil)
	}
	p, err := check("p", src, std)
	if err != nil {
		t.Fatal(err)
	}
	var names func(s *types.Scope) []string
	names = func(s *types.Scope) []string {
		out := s.Names()
		for child := range s.Children() {
			out = append(out, names(child)...)
		}
		return out
	}
	f := p.Scope().Lookup("F").(*types.Func)
	if got := names(f.Scope()); len(got) != 7 {
		t.Fatalf("F's scope has %v before", got)
	}
	signature := f.String()
	dropLocals(p)
	if got := names(f.Scope()); len(got) != 0 {
		t.Errorf("F's scope still has %v", got)
	}
	if got := names(p.Scope()); len(got) != 4 {
		t.Errorf("the package has %v, want its three declarations and the import of fmt", got)
	}
	if f.String() != signature {
		t.Errorf("F is %s, and was %s", f, signature)
	}
	imp := importerFunc(func(path string) (*types.Package, error) {
		if path == "p" {
			return p, nil
		}
		return std.Import(path)
	})
	if _, err := check("q", `package q

import "p"

var t = &p.T[string]{F: "a"}
var s string = t.M("b")
var n, err = p.F(p.V, s)
`, imp); err != nil {
		t.Error(err)
	}
}
