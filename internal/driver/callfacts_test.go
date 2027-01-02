package driver

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/ssa"

	"github.com/golyze/golyze/internal/load"
)

// reachFact says by the name of each function whether it calls one that takes a context,
// and through what, as contextcheck's fact does.
type reachFact map[string]reached

type reached struct {
	Yes     bool
	Through []string
}

func (*reachFact) AFact() {}

// newReach makes an analyzer with that fact. seen gets the fact that it exports about each
// package, and reads what it was told about the functions that each package calls.
func newReach(seen, reads func(pkg string, fact reachFact)) *analysis.Analyzer {
	a := &analysis.Analyzer{Name: "reach", Doc: "reach", Requires: []*analysis.Analyzer{buildssa.Analyzer}, FactTypes: []analysis.Fact{new(reachFact)}}
	a.Run = func(pass *analysis.Pass) (any, error) {
		form := pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA)
		if form.Pkg.Prog.ImportedPackage("context") == nil {
			return nil, nil
		}
		skipped := map[token.Pos]bool{}
		for _, f := range pass.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Doc != nil {
					skipped[fd.Name.Pos()] = slices.ContainsFunc(fd.Doc.List, func(c *ast.Comment) bool { return c.Text == "// reach: skip" })
				}
			}
		}
		here, told := reachFact{}, reachFact{}
		var visit func(fn *ssa.Function) (reached, bool)
		visit = func(fn *ssa.Function) (reached, bool) {
			key := fn.RelString(nil)
			if r, ok := here[key]; ok {
				return r, true
			}
			if fn.Pkg != nil {
				var fact reachFact
				if pass.ImportPackageFact(fn.Pkg.Pkg, &fact) {
					if r, ok := fact[key]; ok {
						if fn.Pkg != form.Pkg {
							told[key] = r
						}
						return r, true
					}
				}
			}
			if fn.Blocks == nil || skipped[fn.Pos()] || takesContext(fn.Signature) {
				return reached{}, false
			}
			here[key] = reached{}
			var r reached
			for _, b := range fn.Blocks {
				for _, in := range b.Instrs {
					call, ok := in.(ssa.CallInstruction)
					if !ok {
						continue
					}
					if takesContext(call.Common().Signature()) {
						r.Yes = true
					} else if to := call.Common().StaticCallee(); to != nil {
						if c, ok := visit(to); ok && c.Yes && !r.Yes {
							r = reached{true, append([]string{to.Name()}, c.Through...)}
						}
					}
				}
			}
			here[key] = r
			return r, true
		}
		for _, fn := range form.SrcFuncs {
			visit(fn)
		}
		reads(pass.Pkg.Path(), told)
		if len(here) > 0 {
			seen(pass.Pkg.Path(), here)
			pass.ExportPackageFact(&here)
		}
		return nil, nil
	}
	return a
}

func takesContext(sig *types.Signature) bool {
	for v := range sig.Params().Variables() {
		if isContext(v.Type()) {
			return true
		}
	}
	return false
}

var callFiles = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.27\n",
	"low/low.go": `package low

import (
	"context"
	"log/slog"
	"net/url"
)

type T struct{ next *T }

func Take(ctx context.Context) {}

func Direct() { Take(context.Background()) }
func Plain() int { return limit + *count }

const limit = 3

var count = new(int)

// Unused is what nothing outside calls.
func Unused() { Direct() }

func Std() { slog.Info("x") }

func (t *T) Method() { t.hidden() }
func (t *T) hidden() { Direct() }

func Stops() { stop(); Direct() }
func stop()  { panic("x") }
func StopsWith() { stopWith(context.Background()); Direct() }
func stopWith(ctx context.Context) { panic("x") }

func Generic() { generic(1) }
func generic[E any](e E) { Direct() }

func Gen[E any](e E)     { Direct() }
func GenNone[E any](e E) { Plain() }
func GenDeep[E any](e E) { Gen([]E{e}) }
func GenSelf[E any](n int, e E) { if n > 0 { GenSelf(n-1, e); GenOther(n, e) } }
func GenOther[E any](n int, e E) { GenSelf(n, e); Direct() }

type Box[E any] struct{ e E }

func (b Box[E]) Method()       { Direct() }
func (b Box[E]) Deep()         { b.hidden() }
func (b *Box[E]) hidden()      { Gen(b.e) }
func (b *Box[E]) Plain()       { Plain() }
type Ints = Box[int]

func Closure() { func() { Direct() }() }

func Hides(url *url.URL, T T) { Direct() }

// Skipped takes none.
// reach: skip
func Skipped() { Direct() }
func CallsSkipped() { Skipped() }

func First(n int) { if n > 0 { second(n) } }
func second(n int) { third(n); Direct() }
func third(n int) { First(n - 1) }
func Third(n int) { third(n) }

func Interface(x interface{ Direct() }) { x.Direct() }

func Value() func() { return Direct }
`,
	"low/asm.go": "package low\n\nfunc NoBody()\n",
	"low/asm.s":  "",
	"plain/plain.go": `package plain

import "example.com/m/low"

func Direct() { low.Direct() }
`,
	"mid/mid.go": `package mid

import (
	"context"

	"example.com/m/low"
	"example.com/m/plain"
)

var _ context.Context

type Embeds struct{ *low.T }

func Direct()        { low.Direct() }
func Plain()         { low.Plain() }
func Method(t low.T) { t.Method() }
func (e Embeds) Own() { e.Method() }
func NotImported()   { plain.Direct() }
func Both()          { low.Hides(nil, low.T{}); low.CallsSkipped() }
func Generic()       { low.Gen(1); low.Box[string]{}.Method() }

type EmbedsBox[E any] struct{ low.Box[E] }
`,
}

const callsAll = `package asker

import (
	"context"

	"example.com/m/low"
	"example.com/m/mid"
	"example.com/m/plain"
)

var _ context.Context

func f(t *low.T, e mid.Embeds) {
	low.Direct(); low.Plain(); low.Std(); t.Method(); low.Generic(); low.Closure()
	low.Hides(nil, *t); low.Skipped(); low.CallsSkipped(); low.Interface(nil); low.Value(); low.NoBody()
	mid.Direct(); mid.Plain(); mid.Method(*t); e.Own(); e.Method(); mid.NotImported(); mid.Both()
	plain.Direct()
}

func stops()     { low.Stops() }
func stopsWith() { low.StopsWith() }
func cycle()     { low.Third(1); low.First(1) }
func generic()   { low.Gen(1); low.Gen(""); low.GenNone(1); low.GenDeep(1); low.Gen(context.Background()); mid.Generic() }
func itself()    { low.GenSelf(1, 1); low.GenOther(1, 1) }
func box(b low.Box[string], i *low.Ints, e mid.EmbedsBox[int]) { b.Method(); b.Deep(); i.Method(); i.Plain(); e.Method() }
`

// runReach loads the module at dir and returns what reach was told in the package asker and
// what it found. asked: its facts are those of the called functions. fromStore: the types
// of the other module are from an earlier run.
func runReach(t *testing.T, dir string, tests, asked, fromStore bool) (told reachFact, found map[string]reachFact) {
	t.Helper()
	name := factType(&analysis.Analyzer{FactTypes: []analysis.Fact{new(reachFact)}})
	if asked {
		depTiers[name], needsImport[name], entryPerFunction[name] = depSkip, "context", true
		defer func() {
			delete(depTiers, name)
			delete(needsImport, name)
			delete(entryPerFunction, name)
		}()
	}
	var mu sync.Mutex
	found = map[string]reachFact{}
	a := newReach(func(pkg string, fact reachFact) {
		mu.Lock()
		defer mu.Unlock()
		if found[pkg] == nil {
			found[pkg] = reachFact{}
		}
		maps.Copy(found[pkg], fact)
	}, func(pkg string, fact reachFact) {
		if pkg == "example.com/asker" {
			told = fact
		}
	})
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{"./..."}, Tests: tests, CgoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var stored *StoredTypes
	if fromStore {
		stored, _ = storeTypes(t, g, "example.com/m/", []*analysis.Analyzer{a})
		clear(found)
	}
	res := Run(g, Options{Fset: token.NewFileSet(), Roots: g.Roots, Analyzers: []*analysis.Analyzer{a}, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]), Prune: true, StoredTypes: stored})
	for _, err := range res.Errors {
		t.Error(err)
	}
	return told, found
}

func compareReach(t *testing.T, got, want reachFact) {
	t.Helper()
	for _, k := range slices.Sorted(maps.Keys(want)) {
		if !reflect.DeepEqual(got[k], want[k]) {
			t.Errorf("%s: got %v, want %v", k, got[k], want[k])
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s has an entry", k)
		}
	}
}

// TestFactsByCall compares what an analyzer of entryPerFunction is told about the functions
// that a package calls with what it finds in an analysis of all of their packages.
func TestFactsByCall(t *testing.T) {
	dir := t.TempDir()
	for file, src := range callFiles {
		writeFile(t, filepath.Join(dir, "dep", file), src)
	}
	asker := filepath.Join(dir, "asker")
	writeFile(t, filepath.Join(asker, "go.mod"), "module example.com/asker\n\ngo 1.27\n\nrequire example.com/m v0.0.0\n\nreplace example.com/m => ../dep\n")
	writeFile(t, filepath.Join(asker, "a.go"), callsAll)
	want, _ := runReach(t, asker, false, false, false)
	got, found := runReach(t, asker, false, true, false)
	compareReach(t, got, want)
	if yes := strings.Count(fmt.Sprint(slices.Collect(maps.Values(want))), "true"); len(want) < 28 || yes < 18 {
		t.Errorf("too little was compared: %d of these are true: %v", yes, want)
	}
	if _, ok := found["example.com/m/low"]["example.com/m/low.Unused"]; ok {
		t.Error("a function that nothing calls was analyzed")
	}
	got, _ = runReach(t, asker, false, true, true)
	compareReach(t, got, want)
}

// TestFactsByCallWithTests has a package whose test imports a package that the package does
// not. The build of the package with its tests then finds more than the one that others
// import, which is what their facts are about.
func TestFactsByCallWithTests(t *testing.T) {
	dir := t.TempDir()
	for file, src := range map[string]string{
		"go.mod": "module example.com/asker\n\ngo 1.27\n",
		"a.go":   "package asker\n\nimport (\n\t\"context\"\n\n\t\"example.com/asker/b\"\n)\n\nvar _ context.Context\n\nfunc f() { b.Through(); b.Direct() }\n",
		"b/b.go": `package b

import (
	"context"

	"example.com/asker/c"
)

func Through() { c.Get().Do() }
func Direct()  { take(context.Background()) }

func take(ctx context.Context) {}
`,
		"b/b_test.go": "package b\n\nimport \"example.com/asker/d\"\n\nvar _ = func() { new(d.T).Do() }\n",
		"c/c.go":      "package c\n\nimport \"example.com/asker/d\"\n\nfunc Get() *d.T { return nil }\n",
		"d/d.go":      "package d\n\nimport \"context\"\n\ntype T struct{}\n\nfunc (*T) Do() { take(context.Background()) }\n\nfunc take(ctx context.Context) {}\n",
	} {
		writeFile(t, filepath.Join(dir, file), src)
	}
	want, _ := runReach(t, dir, true, false, false)
	got, _ := runReach(t, dir, true, true, false)
	compareReach(t, got, want)
	if !want["example.com/asker/b.Direct"].Yes || want["example.com/asker/b.Through"].Yes {
		t.Errorf("the test does not show the difference: %v", want)
	}
}
