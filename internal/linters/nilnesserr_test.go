package linters

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alingse/nilnesserr"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
)

// TestNilnesserr runs the rule on the test data of its module.
func TestNilnesserr(t *testing.T) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/alingse/nilnesserr").Output()
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, filepath.Join(strings.TrimSpace(string(dir)), "testdata"), nilnesserrLinter().Checks[0].Analyzer, "nilnesserr", "cgo")
}

// TestPartialSSA compares the functions of partialSSA with those of buildssa, for
// packages that call functions and methods of others in many ways.
func TestPartialSSA(t *testing.T) {
	pkgs, err := packages.Load(&packages.Config{Mode: packages.LoadAllSyntax}, "net/http", "encoding/json", "go/types", "golang.org/x/tools/go/packages")
	if err != nil {
		t.Fatal(err)
	}
	functions := func(s *buildssa.SSA) string {
		var b strings.Builder
		for _, fn := range s.SrcFuncs {
			fn.WriteTo(&b)
		}
		return b.String()
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			t.Fatal(p.Errors)
		}
		pass := &analysis.Pass{Fset: p.Fset, Files: p.Syntax, Pkg: p.Types, TypesInfo: p.TypesInfo, ResultOf: map[*analysis.Analyzer]any{ctrlflow.Analyzer: new(ctrlflow.CFGs)}}
		full, err := buildssa.Analyzer.Run(pass)
		if err != nil {
			t.Fatal(err)
		}
		want := functions(full.(*buildssa.SSA))
		if len(want) < 10000 {
			t.Errorf("%s: only %d bytes of SSA", p.PkgPath, len(want))
		}
		if got := functions(partialSSA(pass)); got != want {
			t.Errorf("%s: the functions differ", p.PkgPath)
		}
	}
}

// TestNilnesserrFilter compares usesCheckedErrorLater with the whole analysis on
// random functions. Short ones, since most of the long ones pass the filter.
func TestNilnesserrFilter(t *testing.T) {
	g := &nilErrorCode{Rand: rand.New(rand.NewPCG(1, 2))}
	found, passed := 0, 0
	const functions = 20000
	for range functions {
		g.Reset()
		for range 1 + g.IntN(3) {
			g.stmt(1 + g.IntN(2))
		}
		src := "func f(a, b, c error, e E, x any, p *P, ok bool) error {\n" + g.String() + "return " + g.err() + "\n}\n"
		pass, findings := nilnesserrPass(t, src)
		switch may := nilErrorCandidates(pass.TypesInfo, pass.Files) != nil; {
		case findings > 0 && !may:
			t.Errorf("the filter leaves out a function with a finding:\n%s", src)
		case may:
			passed++
		}
		if findings > 0 {
			found++
		}
	}
	t.Logf("of %d functions, %d have findings and %d pass the filter", functions, found, passed)
	if found < functions/100 || passed > functions*9/10 {
		t.Error("the functions say too little about the filter")
	}
}

// nilnesserrPass runs the analyzer of the module, without the filter, on a
// function f.
func nilnesserrPass(t *testing.T, f string) (pass *analysis.Pass, findings int) {
	t.Helper()
	const declarations = `package p
type E interface { error; F() }
type P struct{}
func (*P) Error() string
func newError() error
func newE() E
func newP() *P
func take(error)
func takeAll(int, ...any)
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", declarations+f, 0)
	if err != nil {
		t.Fatalf("%v\n%s", err, f)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		Instances: map[*ast.Ident]types.Instance{}, FileVersions: map[*ast.File]string{},
	}
	files, pkg := []*ast.File{file}, types.NewPackage("p", "p")
	if err := types.NewChecker(&types.Config{}, fset, pkg, info).Files(files); err != nil {
		t.Fatalf("%v\n%s", err, f)
	}
	built := ssa.NewProgram(fset, 0).CreatePackage(pkg, files, info, false)
	built.Build()
	funcs := []*ssa.Function{built.Func("f")}
	for i := 0; i < len(funcs); i++ {
		funcs = append(funcs, funcs[i].AnonFuncs...)
	}
	a, err := nilnesserr.NewAnalyzer(nilnesserr.LinterSetting{})
	if err != nil {
		t.Fatal(err)
	}
	pass = &analysis.Pass{
		Analyzer: a, Fset: fset, Files: files, Pkg: pkg, TypesInfo: info,
		ResultOf: map[*analysis.Analyzer]any{buildssa.Analyzer: &buildssa.SSA{Pkg: built, SrcFuncs: funcs}},
		Report:   func(analysis.Diagnostic) { findings++ },
	}
	if _, err := a.Run(pass); err != nil {
		t.Fatal(err)
	}
	return pass, findings
}

// nilErrorCode writes random statements that compare, copy and use the
// parameters of the function in TestNilnesserrFilter.
type nilErrorCode struct {
	*rand.Rand
	strings.Builder
	labels int
}

func (g *nilErrorCode) pick(options ...string) string { return options[g.IntN(len(options))] }

func (g *nilErrorCode) err() string { return g.pick("a", "a", "b", "b", "c", "e") }

func (g *nilErrorCode) printf(format string, args ...any) { fmt.Fprintf(g, format, args...) }

func (g *nilErrorCode) cond() string {
	op := g.pick("==", "!=")
	switch g.IntN(9) {
	case 0:
		return g.err() + op + g.pick("a", "b", "c")
	case 1:
		return g.pick("x", "p") + op + "nil"
	case 2:
		return "nil" + op + g.err()
	case 3:
		return "(" + g.cond() + g.pick("&&", "||") + g.cond() + ")"
	case 4:
		return "ok"
	}
	return g.err() + op + "nil"
}

func (g *nilErrorCode) simple() string {
	switch g.IntN(12) {
	case 0:
		return "a, b = b, a"
	case 1:
		return "x = " + g.err()
	case 2:
		return "a, ok = x.(error)"
	case 3:
		return "e, ok = " + g.pick("a", "b", "x") + ".(E)"
	case 4:
		return g.pick("e = newE()", "p = newP()")
	case 5, 6, 7:
		return g.pick("a", "b", "c") + " = " + g.pick("a", "b", "c", "e", "nil", "newError()", "error(a)", "error(e)", "(b)", "error(error(c))")
	case 8:
		return g.pick("take(", "takeAll(1, ", "take(") + g.err() + ")"
	}
	return "return " + g.err()
}

func (g *nilErrorCode) block(depth int) {
	g.printf("{\n")
	for range 1 + g.IntN(3) {
		g.stmt(depth)
	}
	g.printf("}")
}

func (g *nilErrorCode) stmt(depth int) {
	kind := g.IntN(13)
	if depth--; depth < 0 {
		kind = 0
	}
	switch kind {
	case 1, 2, 3, 4, 5:
		g.printf("if %s ", g.cond())
		if g.block(depth); g.IntN(3) == 0 {
			g.printf(" else ")
			g.block(depth)
		}
	case 6:
		g.printf("switch %s {\n", g.err())
		for _, c := range []string{"default", "case nil", "case " + g.pick("a", "b", "c")} {
			g.printf("%s:\n", c)
			g.stmt(depth)
		}
		g.printf("}")
	case 7:
		g.printf("switch {\n")
		for _, c := range []string{"default", "case " + g.cond(), "case " + g.cond()} {
			g.printf("%s:\n", c)
			g.stmt(depth)
		}
		g.printf("}")
	case 8:
		g.printf("switch z := %s.(type) {\n", g.pick("a", "b", "x"))
		for _, c := range []string{"default:\nx = z", "case nil:\nx = z", "case E:\ntake(z)"} {
			g.printf("%s\n", c)
			g.stmt(depth)
		}
		g.printf("}")
	case 9:
		g.printf("for i := 0; i < 3; %s ", g.pick("a = newError()", "take(a)", "take(b)", "i++"))
		g.block(depth)
	case 10:
		g.printf("func() {\n_ = func() error {\n")
		g.stmt(depth)
		g.printf("return %s\n}\n}()", g.err())
	case 11:
		if g.IntN(8) == 0 {
			g.labels++
			g.printf("goto l%d\nl%d:\n", g.labels, g.labels)
		}
		g.printf("%s", g.simple())
	default:
		g.printf("%s", g.simple())
	}
	g.printf("\n")
}
