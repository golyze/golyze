package linters

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"

	gocriticlinter "github.com/go-critic/go-critic/linter"
	"golang.org/x/tools/go/analysis"
)

func TestGocriticEmbeddedTable(t *testing.T) {
	if _, err := gocriticInfos(); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, info := range gocriticlinter.GetCheckersInfo() {
		if info.EmbeddedRuleguard {
			got[info.Name] = strings.Join(info.Tags, " ") + "|" + info.Summary
		}
	}
	for _, e := range embeddedGocritic {
		if got[e.name] != e.tags+"|"+e.summary {
			t.Errorf("embedded checker %s: table has %q|%q, library has %q", e.name, e.tags, e.summary, got[e.name])
		}
		delete(got, e.name)
	}
	for name := range got {
		t.Errorf("embedded checker %s is missing from embeddedGocritic", name)
	}
}

func TestGocriticDefaults(t *testing.T) {
	l := Get("gocritic")
	var def []string
	for _, c := range l.Checks {
		if c.Default {
			def = append(def, c.Name)
		}
	}
	for _, want := range []string{"appendAssign", "argOrder", "captLocal", "singleCaseSwitch", "underef"} {
		if !slices.Contains(def, want) {
			t.Errorf("%s should be a default checker", want)
		}
	}
	for _, not := range []string{"hugeParam", "importShadow", "commentedOutCode", "ruleguard"} {
		if slices.Contains(def, not) {
			t.Errorf("%s should not be a default checker", not)
		}
	}
}

func TestGocriticParams(t *testing.T) {
	l := Get("gocritic")
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"paramsonly": false}}); err != nil {
		t.Fatal(err)
	}
	infos, err := gocriticInfos()
	if err != nil {
		t.Fatal(err)
	}
	if v := infos["captLocal"].Params["paramsOnly"].Value; v != false {
		t.Errorf("paramsOnly = %v", v)
	}
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"nope": 1}}); err == nil {
		t.Error("unknown option accepted")
	}
	if err := configure(t, l, map[string]map[string]any{"hugeParam": {"sizeThreshold": "x"}}); err == nil {
		t.Error("wrong type accepted")
	}
	if err := configure(t, l, map[string]map[string]any{"captLocal": {"paramsOnly": true}}); err != nil {
		t.Fatal(err)
	}
}

func TestTrimGoVersion(t *testing.T) {
	for in, want := range map[string]string{"1.22.3": "1.22", "1.22": "1.22", "1.23rc1": "1.23", "": ""} {
		if got := trimGoVersion(in); got != want {
			t.Errorf("trimGoVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGocriticEvalOrderFuncField(t *testing.T) {
	const decls = `package p

type s struct{ f func(...*s) int }

func (s) value() int    { return 0 }
func (*s) pointer() int { return 0 }

type named func() int

type n struct{ f named }

type e struct{ s }

type g[T any] struct{ f func() T }

type i interface{ m() int }

`
	for _, tc := range []struct {
		name, src string
		want      int
	}{
		{"field", "func _(x s) (s, int) { return x, x.f() }", 0},
		{"field of a pointer", "func _(x *s) (*s, int) { return x, x.f() }", 0},
		{"field given the address", "func _(x s) (s, int) { return x, x.f(&x) }", 1},
		{"promoted field", "func _(x e) (e, int) { return x, x.f() }", 0},
		{"field of a generic type", "func _(x g[int]) (g[int], int) { return x, x.f() }", 0},
		{"field of a type parameter", "func _[T any](x g[T]) (g[T], T) { return x, x.f() }", 0},
		{"field of a named type", "func _(x n) (n, int) { return x, x.f() }", 0},
		{"pointer method", "func _(x s) (s, int) { return x, x.pointer() }", 1},
		{"value method", "func _(x s) (s, int) { return x, x.value() }", 0},
		{"interface method", "func _(x i) (i, int) { return x, x.m() }", 0},
		{
			"method after a field",
			"func _(x s) (s, int) { return x, x.f() }\nfunc _(x s) (s, int) { return x, x.pointer() }",
			1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "p.go", decls+tc.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			info := &types.Info{
				Types:      map[ast.Expr]types.TypeAndValue{},
				Defs:       map[*ast.Ident]types.Object{},
				Uses:       map[*ast.Ident]types.Object{},
				Selections: map[*ast.SelectorExpr]*types.Selection{},
			}
			pkg, err := new(types.Config).Check("p", fset, []*ast.File{f}, info)
			if err != nil {
				t.Fatal(err)
			}
			uses := len(info.Uses)
			got := 0
			pass := &analysis.Pass{
				Fset: fset, Files: []*ast.File{f}, Pkg: pkg, TypesInfo: info,
				Report: func(analysis.Diagnostic) { got++ },
			}
			if _, err := gocriticAnalyzer("evalOrder", "").Run(pass); err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("%d findings, want %d", got, tc.want)
			}
			// Other analyzers read the same information.
			if len(info.Uses) != uses {
				t.Errorf("%d uses left of %d", len(info.Uses), uses)
			}
		})
	}
}
