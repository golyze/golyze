package check

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

const functionsSource = `package p

import (
	"errors"
	str "strings"
)

// func commented() {}

type T[P any] struct{ v P }

func (t *T[P]) Get(def P) (out P) {
	type local struct{ T[P] }
	if t == nil {
		return def
	}
	out = local{*t}.v
	return
}

func Join[S ~[]string](s S, sep string) string { return str.Join(s, sep) + "}" }

func Shadow(errors string) (err error) {
	{
		errors := len(errors)
		_ = errors
	}
	return nil
}

func Calls(n int, _ ...interface{ Error() string }) error {
	if later(n) > limit {
		return errors.New("func f() {")
	}
	return func() error { return nil }()
}

func Hides(T T[int], str str.Builder, later, limit int, rest ...*T[string]) (n int, out *T[bool]) {
	for _, t := range rest {
		n += len(t.v) + str.Len() + T.v + later + limit
	}
	return n, nil
}

func (T *T[P]) Hides(def P) P { return T.Get(def) }

func NoBody(int)

const limit = 3

func later(n int) int { return n }
`

// TestCheckFunction compares what the check of a function apart from its package finds
// out about each expression and name with what the check of the package does.
func TestCheckFunction(t *testing.T) {
	fset := token.NewFileSet()
	std := importer.ForCompiler(fset, "source", nil)
	check := func(mode parser.Mode, blank bool) (*types.Package, *types.Info, *ast.File) {
		src := []byte(functionsSource)
		if blank {
			src = BlankBodies(src)
		}
		f, err := parser.ParseFile(fset, "p.go", src, mode)
		if err != nil {
			t.Fatal(err)
		}
		info := newFunctionInfo()
		conf := types.Config{Importer: std, IgnoreFuncBodies: blank, Error: func(err error) {
			if !strings.Contains(err.Error(), "imported") && !strings.Contains(err.Error(), "missing function body") {
				t.Error(err)
			}
		}}
		pkg, _ := conf.Check("p", fset, []*ast.File{f}, info)
		return pkg, info, f
	}
	_, whole, wholeFile := check(parser.SkipObjectResolution, false)
	pkg, _, file := check(parser.SkipObjectResolution, true)
	s, err := NewSource(fset.File(file.Pos()), []byte(functionsSource))
	if err != nil {
		t.Fatal(err)
	}
	p := &load.Package{PkgPath: "p", Name: "p", ImportMap: map[string]string{}}
	for _, path := range []string{"errors", "strings"} {
		p.Imports = append(p.Imports, &load.Package{ID: path, PkgPath: path, Name: path, Standard: true})
	}
	shift := int(file.FileStart - wholeFile.FileStart)
	seen := 0
	for _, d := range wholeFile.Decls {
		want, ok := d.(*ast.FuncDecl)
		if !ok {
			continue
		}
		var fn *types.Func
		if want.Recv != nil {
			obj, _, _ := types.LookupFieldOrMethod(pkg.Scope().Lookup("T").Type(), true, pkg, want.Name.Name)
			fn = obj.(*types.Func)
		} else {
			fn = pkg.Scope().Lookup(want.Name.Name).(*types.Func)
		}
		fd, err := s.Parse(fn)
		if want.Body == nil {
			if err == nil {
				t.Errorf("%s has a body", want.Name.Name)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", want.Name.Name, err)
		}
		got, err := CheckFunction(fset, p, s, fn, fd, func(path string) *types.Package {
			imp, err := std.Import(path)
			if err != nil {
				t.Error(err)
			}
			return imp
		})
		if err != nil {
			t.Fatalf("%s: %v", want.Name.Name, err)
		}
		if int(got.Decl.Pos()-want.Pos()) != shift || int(got.Decl.End()-want.End()) != shift {
			t.Errorf("%s is at %v", want.Name.Name, fset.Position(got.Decl.Pos()))
		}
		seen++
		a, b := described(want, whole, 0), described(got.Decl, got.Info, shift)
		for pos, s := range a {
			if b[pos] != s {
				t.Errorf("%s: %v: got %q, want %q", want.Name.Name, fset.Position(pos), b[pos], s)
			}
		}
		if len(a) != len(b) {
			t.Errorf("%s: %d descriptions, want %d", want.Name.Name, len(b), len(a))
		}
	}
	if seen != 7 {
		t.Errorf("%d functions were compared", seen)
	}
	if n := pkg.Scope().NumChildren(); n > 1 {
		t.Errorf("%d scopes are left in the package, want that of the file", n)
	}
}

func newFunctionInfo() *types.Info {
	return &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{},
	}
}

// described has what info says about the expressions in fd, by position less shift.
func described(fd *ast.FuncDecl, info *types.Info, shift int) map[token.Pos]string {
	out := map[token.Pos]string{}
	ast.Inspect(fd, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		if tv, ok := info.Types[e]; ok && e != ast.Expr(fd.Type) {
			out[e.Pos()-token.Pos(shift)] += "type " + tv.Type.String() + "; "
		}
		if id, ok := e.(*ast.Ident); ok {
			if obj := info.ObjectOf(id); obj != nil {
				out[e.Pos()-token.Pos(shift)] += "object " + types.ObjectString(obj, nil) + "; "
			}
		}
		if sel, ok := e.(*ast.SelectorExpr); ok && info.Selections[sel] != nil {
			out[e.Pos()-token.Pos(shift)] += "selection " + info.Selections[sel].String() + "; "
		}
		return true
	})
	return out
}
