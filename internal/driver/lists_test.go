package driver

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"testing"

	"github.com/nishanths/exhaustive/passes/exhaustive"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// TestListsForResult checks that the analyzers of listsForResult export the same facts
// whatever AllObjectFacts returns, and that they still have the names written there.
func TestListsForResult(t *testing.T) {
	const src = `package p

import "time"

type E int

const (
	A E = iota
	B = A | 1<<3
)

const C time.Month = 1

type T = time.Month
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}}
	pkg, err := (&types.Config{Importer: importer.ForCompiler(fset, "source", nil)}).Check("p", fset, []*ast.File{f}, info)
	if err != nil {
		t.Fatal(err)
	}
	left := maps.Clone(listsForResult)
	for _, a := range Closure([]*analysis.Analyzer{exhaustive.Analyzer}) {
		if !left[factType(a)] {
			continue
		}
		delete(left, factType(a))
		facts := func(list func() []analysis.ObjectFact) map[string]bool {
			out := map[string]bool{}
			_, err := a.Run(&analysis.Pass{
				Analyzer: a, Fset: fset, Files: []*ast.File{f}, Pkg: pkg, TypesInfo: info,
				ResultOf:         map[*analysis.Analyzer]any{inspect.Analyzer: inspector.New([]*ast.File{f})},
				ImportObjectFact: func(types.Object, analysis.Fact) bool { return false },
				ExportObjectFact: func(o types.Object, f analysis.Fact) { out[fmt.Sprintf("%s %T %+v", o.Name(), f, f)] = true },
				AllObjectFacts:   list,
			})
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		called := false
		none := facts(func() []analysis.ObjectFact { called = true; return nil })
		all := facts(func() []analysis.ObjectFact {
			// A fact of its own type about each object, also that of another package.
			var out []analysis.ObjectFact
			for _, o := range []types.Object{pkg.Scope().Lookup("A"), pkg.Imports()[0].Scope().Lookup("January")} {
				if a.Name == "finder" {
					o = o.Type().(*types.Named).Obj()
				}
				out = append(out, analysis.ObjectFact{Object: o, Fact: a.FactTypes[0]})
			}
			return out
		})
		if !called || len(none) == 0 || !maps.Equal(none, all) {
			t.Errorf("%s: facts %v without a list, %v with one; called %v", a.Name, none, all, called)
		}
	}
	if len(left) > 0 {
		t.Errorf("exhaustive requires no analyzer with these facts: %v", left)
	}
}
