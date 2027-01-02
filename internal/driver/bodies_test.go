package driver

import (
	"bytes"
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/go/types/objectpath"
	"honnef.co/go/tools/analysis/facts/nilness"
	"honnef.co/go/tools/analysis/facts/purity"
	"honnef.co/go/tools/staticcheck/sa5012"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/stdfacts"
	"github.com/golyze/golyze/internal/third_party/xtools/printf"
)

var bodyAnalyzers = []*analysis.Analyzer{printf.Analyzer, ctrlflow.Analyzer, purity.Lazy, nilness.Analysis, sa5012.Analyzer}

// registerAll registers the facts of every analyzer golyze has, which the
// facts of the standard library are.
func registerAll() []*analysis.Analyzer {
	var all []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			all = append(all, c.Analyzer)
		}
	}
	facts := FactAnalyzers(all)
	RegisterFacts(facts)
	return facts
}

// TestStdFactNames compares what golyze knows by name about the standard
// library, before any type check, with the facts it ships.
func TestStdFactNames(t *testing.T) {
	registerAll()
	funcs, methods, even := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, key := range stdfacts.Keys() {
		b, err := stdfacts.Load(key, nil)
		if err != nil {
			t.Fatal(err)
		}
		exports, err := stdfacts.LoadTypes(key)
		if err != nil {
			t.Fatal(err)
		}
		fset, imports := token.NewFileSet(), map[string]*types.Package{}
		for path, data := range b.Packages {
			if slices.Contains(strings.Split(path, "/"), "internal") || strings.HasPrefix(path, "vendor/") {
				continue
			}
			for r := bytes.NewReader(data); r.Len() > 0; {
				facts, err := decodeList(r)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range facts {
					a := f.Analyzer
					if a != ctrlflow.Analyzer.Name && a != sa5012.Analyzer.Name || f.Object == "" {
						continue
					}
					pkg := imports[path]
					if pkg == nil || !pkg.Complete() {
						data, err := exports.Package(path)()
						if err != nil {
							t.Fatal(err)
						}
						if pkg, err = gcexportdata.Read(bytes.NewReader(data), fset, imports, path); err != nil {
							t.Fatal(err)
						}
					}
					obj, err := objectpath.Object(pkg, f.Object)
					if err != nil {
						continue // not exported
					}
					fn, isFunc := obj.(*types.Func)
					switch {
					case a == sa5012.Analyzer.Name:
						even[path+"."+strings.SplitN(string(f.Object), ".", 2)[0]] = true
					case !isFunc || !fn.Exported():
					case fn.Signature().Recv() != nil:
						methods[fn.Name()] = true
					default:
						funcs[path+"."+fn.Name()] = true
					}
				}
			}
		}
	}
	for _, c := range []struct {
		name      string
		has, want map[string]bool
	}{{"stdNeverReturns", stdNeverReturns, funcs}, {"stdNeverMethods", stdNeverMethods, methods}, {"stdEven", stdEven, even}} {
		if !maps.Equal(c.has, c.want) {
			t.Errorf("%s has %v, want %v", c.name, slices.Sorted(maps.Keys(c.has)), slices.Sorted(maps.Keys(c.want)))
		}
	}
}

// bodyShapes has functions that golyze must not take for ones without facts.
const bodyShapes = `package shapes

import (
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"os"
	"strings"
	"testing"

	"example.com/m/below"
)

func Panics() { panic(1) }
func Paren() { (panic)(1) }
func Exits() { os.Exit(1) }
func Renamed() { stdlog.Fatal() }
func Loops() { for { } }
func Blocks() { select {} }
func Below() { below.Stop() }
func BelowUnexported() { below.Quits() }
func BelowMethod(t *below.T) { t.Ends() }
func Method(l *stdlog.Logger) { l.Fatalln() }
func Test(t testing.TB) { t.FailNow() }
func Embedded(s struct{ *below.T }) { s.Halt() }
func Field() { hold.t.Halt() }
func Chained() { below.New().Halt() }
func Generic[T any]() { stop[T]() }
func Labeled() { L: for { continue L } }
func Goto() { L: goto L }
func Leaves() { L: for { break L } }
func Local() { quit() }
func LocalPair() { ping() }
func Shadow(os interface{ Exit(int) }) { os.Exit(1) }
func ShadowedBy(strings *below.T) { strings.Halt() }
func Deferred() { defer panic(1) }
func Literal() { func() { panic(1) }() }
func Either(x bool) { if x { panic(1) } else { os.Exit(1) } }
func EitherReturns(x bool) { if x { return }; panic(1) }
func Switch(x int) { switch x { case 1: panic(1); default: os.Exit(1) } }
func SwitchNoDefault(x int) { switch x { case 1: panic(1) } }
func SwitchBreak(x int) { switch { case x > 1: break; default: panic(1) } }
func Fall(x int) { switch x { case 1: fallthrough; default: panic(1) } }
func Types(x any) { switch x.(type) { case int: panic(1); default: panic(2) } }
func Selects(c chan int) { select { case <-c: panic(1); case c <- 1: panic(2) } }
func Block() { { panic(1) } }
func Setup() { setup() }
func setup() { SetInside = func(f string, a ...any) { fmt.Printf(f, a...) } }
func init() { SetInInit = func(f string, a ...any) { fmt.Printf(f, a...) } }
func (T) Value() { panic(1) }
func (t *T) Self() { t.Value() }

type T struct{ n int }

var hold struct{ t *below.T }

type Wrapped struct{ *below.T }

func fromBelow() *below.T { return hold.t }

func stop[T any]() { panic(1) }
func quit() { panic(1) }
func ping() { pong() }
func pong() { ping() }

func Printf(f string, a ...any) { fmt.Printf(f, a...) }
func Fprintf(w io.Writer, f string, a ...any) { fmt.Fprintf(w, f, a...) }
func Inner(f string, a ...any) { inner(f, a...) }
func inner(f string, a ...any) string { return fmt.Sprintf(f, a...) }
func Println(a ...any) { fmt.Println(a...) }
func Errorf(f string, a ...interface{}) error { return fmt.Errorf(f, a...) }
func Alias(f string, a ...Any) { fmt.Printf(f, a...) }
func Prints(f string, a ...any) { below.Logf(f, a...) }
func PrintsParen(f string, a ...any) { (fmt.Printf)(f, a...) }
func PrintsConst(a ...any) { fmt.Printf("%d", a...) }
func PrintsPrefix(f string, a ...any) { fmt.Printf("x: "+f, a...) }
func (T) Logf(f string, a ...any) { fmt.Printf(f, a...) }

type Any = any

var PrintVar = func(f string, a ...any) { fmt.Printf(f, a...) }

var PrintSet, SetInside, SetInInit func(f string, a ...any)

func PrintsByVar(f string, a ...any) { printVar(f, a...) }
func PrintsByField(f string, a ...any) { printer.field(f, a...) }

var printVar = func(f string, a ...any) { fmt.Printf(f, a...) }

var printer struct{ field func(f string, a ...any) }

func init() { printer.field = func(f string, a ...any) { fmt.Printf(f, a...) } }

type Hook struct{ Print func(f string, a ...any) }

func (h *Hook) Set() { h.Print = func(f string, a ...any) { fmt.Printf(f, a...) } }

func SetsVar() { PrintSet = func(f string, a ...any) { fmt.Printf(f, a...) } }

func Pure(x int) int { return x + 1 }
func PureString(s string) string { return strings.ToUpper(s) }
func PureStruct(t T) int { return t.n }
func PureCalls(x int) int { return pure(x) + below.Twice(x) }
func PureLoop(x int) (n int) { for n < x { n++ }; return n }
func (t T) PureMethod() int { return t.n }
func ImpureParam(x *int) int { return *x }
func ImpurePrints(x int) int { println(x); return x }
func PureNamed(x Int) Int { return x }
func pure(x int) int { return x * 2 }

type Int int

func Never() error { return &myErr{} }
func NeverTyped() error { var e *myErr; return e }
func NeverHelper() error { return newErr() }
func NeverField(h struct{ e *myErr }) error { return h.e }
func NeverNew() error { return errors.New("x") }
func NeverBelow() error { return below.Err() }
func NeverPair() (int, error) { return 1, newErr() }
func NeverNamed() (err error) { err = newErr(); return }
func NeverConvert() error { return error(newErr()) }
func NeverIndex(es []*myErr) error { return es[0] }
func NeverAfterFatal(x bool) error { if x { return newErr() }; stdlog.Fatal(); return nil }
func NeverAfterSwitch(x int) error { switch x { case 1: return newErr(); default: panic(1) }; return nil }
func NeverAfterLoop() error { for { if hold.t == nil { return newErr() } }; return nil }
func NeverAfterBelow(x bool) error { if x { return newErr() }; below.Stop(); return nil }
func NeverAfterOwn(x bool) error { if x { return newErr() }; quit(); return nil }
func NeverAfterValue(x bool) error { if x { return newErr() }; n := number(); _ = n; return nil }
func NeverAfterCond(x bool) error { if x { return newErr() }; if number() > 1 { return nil }; return nil }
func NeverInReturn(x bool) (error, int) { if x { return newErr(), 1 }; return nil, number() }
func NeverInArgument(x bool) error { if x { return newErr() }; println(number()); return nil }
func NeverInFor(x bool) error { if x { return newErr() }; for number() > 1 { }; return nil }
func NeverInRange(x bool) error { if x { return newErr() }; for range number() { }; return nil }
func NeverInIndex(x bool, m map[int]int) error { if x { return newErr() }; m[number()]++; return nil }
func NeverInSend(x bool, c chan int) error { if x { return newErr() }; c <- number(); return nil }
func NeverInGeneric(x bool) error { if x { return newErr() }; n := value[int](); _ = n; return nil }
func NeverInTag(x bool) error { if x { return newErr() }; switch number() { }; return nil }
func NeverInCase(x bool) error { if x { return newErr() }; switch { case number() > 1: }; return nil }
func NeverInComm(x bool, c chan int) error { if x { return newErr() }; select { case c <- number(): }; return nil }
func NeverInGo(x bool) error { if x { return newErr() }; go println(number()); return nil }
func NeverInDefer(x bool) error { if x { return newErr() }; defer println(number()); return nil }
func number() int { panic(1) }
func value[T any]() T { panic(1) }
func NeverFarFatal() error { return below.NewOrStop(true) }
func MaybeAfterLoop(xs []int) error { for range xs { return newErr() }; return nil }
func MaybeInLoop(xs []int) error { for range xs { return nil }; return newErr() }
func MaybeInSwitch(x int) error { switch x { case 1: return nil }; return newErr() }
func Maybe(x bool) error { if x { return nil }; return newErr() }
func (t T) NeverMethod() fmt.Stringer { var s *str; return s }
func NeverAny() Any { var s *str; return s }
func newErr() *myErr { var e *myErr; return e }

type myErr struct{}

func (*myErr) Error() string { return "" }

type str struct{}

func (*str) String() string { return "" }

func Pairs(kv ...string) { if len(kv)%2 != 0 { panic("odd") } }
func PairsBelow(kv ...string) { below.Pairs(kv...) }
func PairsReplacer(kv ...string) { strings.NewReplacer(kv...) }
func PairsHelper(kv []string) { pairs(kv) }
func PairsNamed(kv List) { pairs(kv) }
func PairsGeneric[S ~[]string](kv S) { if len(kv)%2 == 1 { panic("odd") } }
func (T) PairsMethod(kv ...any) { if len(kv)%2 != 0 { panic("odd") } }
func pairs(kv []string) { if len(kv)%2 != 0 { panic("odd") } }
func PairsRemainder(kv ...string) { n := len(kv); n %= 2; if n != 0 { panic("odd") } }
func PairsAssigned(kv ...string) { all := kv; Pairs(all...) }
func PairsDeclared(kv ...string) { var all = kv; Pairs(all...) }
func PairsParens(kv ...string) { Pairs((kv)...) }

type List []string
`

// shapeFiles is a module with bodyShapes and packages that it calls.
var shapeFiles = map[string]string{
	"go.mod":           "module example.com/m\n\ngo 1.27\n",
	"shapes/s.go":      bodyShapes,
	"shapes/s_test.go": "package shapes\n\nvar forTests int\n",
	// It imports nothing, and calls what the types in s.go have from below.
	"shapes/other.go": "package shapes\n\nfunc OtherFile() { hold.t.Halt() }\nfunc OtherFileCall() { fromBelow().Halt() }\nfunc (w Wrapped) OtherFile() { w.Halt() }\nfunc OtherFileNil(x bool) error { if x { return newErr() }; hold.t.Halt(); return nil }\n",
	// Any function can be one of the package imported with a dot, so all bodies here are kept.
	"shapes/dot.go": "package shapes\n\nimport . \"example.com/m/dot\"\n\nfunc Dot() { DotStop() }\n",
	"onlyvar/v.go":  "package onlyvar\n\nimport \"fmt\"\n\nvar Printf = func(f string, a ...any) { inner(f, a...) }\n\nfunc inner(f string, a ...any) { fmt.Printf(f, a...) }\n",
	"printer/p.go": `package printer

import "fmt"

type Logger interface{ Logf(f string, a ...any) }

type std struct{}

func (std) Logf(f string, a ...any) { fmt.Printf(f, a...) }

var Std Logger = std{}

func Use() { var l Logger = std{}; l.Logf("") }
`,
	"below/b.go": `package below

import "fmt"

type T struct{}

func New() *T { return new(T) }
func (*T) Halt() { panic(1) }
func Stop() { panic(1) }
func Logf(f string, a ...any) { fmt.Printf(f, a...) }
func Twice(x int) int { return x + x }
func Err() error { return fmt.Errorf("x") }

type E struct{}

func (*E) Error() string { return "" }

func NewOrStop(x bool) *E { if x { return &E{} }; Stop(); return nil }
func Pairs(kv ...string) { if len(kv)%2 != 0 { panic(1) } }
func Quits() { quits() }
func quits() { panic(1) }
func (*T) Ends() { ends() }
func ends() { quits() }
`,
	"dot/d.go":    "package dot\n\nfunc DotStop() { panic(1) }\n",
	"cmd/main.go": "package main\n\nimport (\n\t_ \"example.com/m/onlyvar\"\n\t_ \"example.com/m/printer\"\n\t_ \"example.com/m/shapes\"\n)\n\nfunc main() {}\n",
}

// TestTrimmedFacts compares the facts about dependencies from the bodies that
// are left of them, and those taken from a root that has its tests too, with
// the facts of checking every body: on bodyShapes, and on golyze itself.
func TestTrimmedFacts(t *testing.T) {
	shapes := t.TempDir()
	for name, src := range shapeFiles {
		writeFile(t, filepath.Join(shapes, name), src)
	}
	for _, tc := range []struct {
		name, dir, main string
		least           int
		// same: no nilness that a rule does not read depends on a dropped body.
		same bool
	}{{"shapes", shapes, "./cmd", 60, true}, {"golyze", "../..", "./cmd/golyze", 10, false}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			full, _ := factsOf(t, tc.dir, "./...", false)
			trimmed, digests := factsOf(t, tc.dir, tc.main, false)
			withTests, reused := factsOf(t, tc.dir, "./...", true)
			n := 0
			for id, bodies := range trimmed {
				want, ok := full[id]
				if !ok {
					t.Errorf("%s is not among the packages", id)
				}
				n += len(want)
				ways := map[string]map[string]bool{"its bodies": bodies}
				if d, ok := reused[id]; ok {
					ways["the root with its tests"] = withTests[id]
					if tc.same && d != digests[id] {
						t.Errorf("%s: another digest from its bodies than from the root with its tests", id)
					}
				}
				for from, got := range ways {
					for f := range want {
						if !got[f] {
							t.Errorf("%s: lost from %s: %s", id, from, f)
						}
					}
					for f := range got {
						if !want[f] {
							t.Errorf("%s: wrong from %s: %s", id, from, f)
						}
					}
				}
			}
			if n < tc.least || len(reused) == 0 {
				t.Errorf("%d facts were compared, want %d or more, and %d packages with tests", n, tc.least, len(reused))
			}
		})
	}
}

// factsOf analyzes the packages of pattern in dir. It returns the facts of
// bodyAnalyzers about each package of the main module that importers can read
// and rules do, by the package's ID, and their digests. With tests, only the
// packages whose facts come from another root have a digest.
func factsOf(t *testing.T, dir, pattern string, tests bool) (facts map[string]map[string]bool, digests map[string][32]byte) {
	t.Helper()
	all := registerAll()
	g, err := load.Load(load.Options{Dir: dir, Patterns: []string{pattern}, Tests: tests, CgoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	key := stdfacts.Key(g.Toolchain, g.GoEnv, nil)
	bundle, err := stdfacts.Load(key, all)
	if err != nil {
		t.Fatal(err)
	}
	facts, digests = map[string]map[string]bool{}, map[string][32]byte{}
	var mu sync.Mutex
	res := Run(g, Options{
		Fset: token.NewFileSet(), Roots: g.Roots, Analyzers: bodyAnalyzers, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]),
		StdFacts: func(p *load.Package) ([]byte, bool) {
			if bundle == nil {
				return nil, false
			}
			b, ok := bundle.Packages[p.PkgPath]
			return b, ok
		},
		Finished: func(f Finished) {
			defer f.Release() // before the packages whose facts come from this one
			p := f.Unit.Pkg
			if !inMainModule(p) || p.ForTest != "" || p.Name == "main" || f.Unit.Types == nil {
				return
			}
			out := map[string]bool{}
			for r := bytes.NewReader(f.Facts); r.Len() > 0; {
				list, err := decodeList(r)
				if err != nil {
					t.Error(err)
					return
				}
				for _, gf := range list {
					if s := readFact(f.Unit.Types, gf); s != "" {
						out[s] = true
					}
				}
			}
			mu.Lock()
			defer mu.Unlock()
			facts[p.ID] = out
			if f.Reused || !tests {
				digests[p.ID] = f.FactsDigest
			}
		},
	})
	for _, err := range res.Errors {
		t.Error(err)
	}
	for _, r := range g.Roots {
		if u := res.Units[r]; u != nil && (u.Files != nil || u.Info != nil) {
			t.Errorf("%s: the syntax and types are still there", r.ID)
		}
	}
	return facts, digests
}

var nilnessResult = regexp.MustCompile(`\{(\w+) (\w+)\}`)

// readFact describes a fact, or returns "" for one that no rule reads: about
// a function that importers cannot call, or of nilness, which only SA4023 reads,
// about a result that is no interface or not one that is wrongly compared.
func readFact(pkg *types.Package, gf gobFact) string {
	obj, err := objectpath.Object(pkg, gf.Object)
	if err != nil {
		return ""
	}
	fn, ok := obj.(*types.Func)
	if ok && !fn.Exported() {
		return ""
	}
	value := fmt.Sprint(gf.Fact)
	if reflect.TypeOf(gf.Fact) == reflect.TypeOf(nilness.Analysis.FactTypes[0]) {
		if !ok {
			return ""
		}
		var wrong []string
		for i, m := range nilnessResult.FindAllStringSubmatch(value, -1) {
			if types.IsInterface(fn.Signature().Results().At(i).Type()) && m[2] == "NeverNil" && (m[1] == "MaybeNil" || m[1] == "AlwaysNil") {
				wrong = append(wrong, fmt.Sprint(i, m[0]))
			}
		}
		if wrong == nil {
			return ""
		}
		value = strings.Join(wrong, " ")
	}
	return fmt.Sprintf("%s: %s (%s): %s", gf.Analyzer, obj, gf.Object, value)
}
