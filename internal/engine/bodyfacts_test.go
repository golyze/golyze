package engine

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// bodyTree has a package w whose functions have facts that come from their
// bodies, and a package a that is wrong by each of them.
var bodyTree = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.27\n",
	".golyze.yaml": `rules:
  govet/printf: error
  staticcheck/SA4017: error
  staticcheck/SA4023: error
  staticcheck/SA5012: error
  govet/lostcancel: error
`,
	"w/w.go": `package w

import (
	"fmt"

	"example.com/m/x"
)

type E struct{}

func (*E) Error() string { return "" }

func Logf(format string, args ...any) { logf(format, args...) }

func logf(format string, args ...any) { fmt.Printf(format, args...) }

func Double(n int) int { return x.Twice(n) }

func NeverNil() error { return newE() }

func newE() *E { var e *E; return e }

func Pairs(kv ...string) {
	if len(kv)%x.Pair != 0 {
		panic("odd")
	}
}

func Stop() { x.Quit() }

// Set is only here to be left out: nothing can be known about it.
func Set(m map[string]int, k string) { m[k] = 1 }

func init() { Set(map[string]int{}, "") }

func Map[T any](s []T, f func(T) T) []T {
	for i := range s {
		s[i] = f(s[i])
	}
	return s
}
`,
	"x/x.go": `package x

import "os"

const Pair = 2

func Twice(n int) int { return 2 * n }

func Quit() { os.Exit(1) }
`,
	"a/a.go": `package a

import (
	"context"

	"example.com/m/w"
)

func Print() { w.Logf("%d", "x") }

func Pure() { w.Double(2) }

func Nil() bool { return w.NeverNil() == nil }

func Odd() { w.Pairs("a") }

func Exits(ctx context.Context, x bool) {
	_, cancel := context.WithCancel(ctx)
	if x {
		w.Stop()
		return
	}
	cancel()
}

func Returns(ctx context.Context, x bool) {
	_, cancel := context.WithCancel(ctx)
	if x {
		w.Set(nil, "")
		return
	}
	cancel()
}
`,
}

// bodyFindings are those in a/a.go. Exits has none: w.Stop never returns.
var bodyFindings = []string{"9 govet/printf", "11 staticcheck/SA4017", "13 staticcheck/SA4023", "15 staticcheck/SA5012", "27 govet/lostcancel", "30 govet/lostcancel"}

// findingsIn lints patterns and returns the findings in a/a.go.
func findingsIn(t *testing.T, dir, cacheDir string, patterns ...string) ([]string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	res, err := Run(Options{Dir: dir, Patterns: patterns, Config: cfg, CacheDir: cacheDir, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, is := range res.Issues {
		if filepath.Base(is.Pos.Filename) == "a.go" {
			out = append(out, fmt.Sprintf("%d %s", is.Pos.Line, is.Rule))
		}
	}
	return out, log.String()
}

// TestModuleBodyFacts lints a package alone, by its file, and with the rest of
// the module: the findings that need a fact from a function body of another
// package of the module are the same, whatever tests that one has.
func TestModuleBodyFacts(t *testing.T) {
	for name, more := range map[string]map[string]string{
		"no tests":        nil,
		"tests in w":      {"w/w_test.go": "package w\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) { Set(map[string]int{}, \"\") }\n"},
		"tests outside w": {"w/w_test.go": "package w_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/a\"\n\t\"example.com/m/w\"\n)\n\nfunc TestW(t *testing.T) { a.Print(); w.Stop() }\n"},
		// go recompiles w for the tests of x, and a for those of w.
		"tests outside x": {
			"x/x_test.go":  "package x_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/w\"\n)\n\nfunc TestX(t *testing.T) { w.Stop() }\n",
			"x/in_test.go": "package x\n\nvar forTests int\n",
		},
		// Each would wait for the facts of the other.
		"tests of two packages that import each other": {
			"w/w_test.go": "package w\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/y\"\n)\n\nfunc TestW(t *testing.T) { y.Y() }\n",
			"y/y.go":      "package y\n\nfunc Y() {}\n",
			"y/y_test.go": "package y\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/w\"\n)\n\nfunc TestY(t *testing.T) { w.Stop() }\n",
		},
		"a test of w that does not compile": {"w/w_test.go": "package w\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) { undefined() }\n"},
		"a rule that needs every body": {
			".golyze.yaml": bodyTree[".golyze.yaml"] + "  local/nothing: error\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			// A Go rule with facts needs the bodies of every dependency.
			useGoRules(t, &analysis.Analyzer{Name: "nothing", Doc: "nothing", FactTypes: []analysis.Fact{new(lossyFact)}, Run: func(*analysis.Pass) (any, error) { return nil, nil }})
			dir := t.TempDir()
			writeTree(t, dir, bodyTree)
			writeTree(t, dir, more)
			for _, pattern := range []string{"./a", "a/a.go", "./..."} {
				if got, _ := findingsIn(t, dir, "", pattern); !slices.Equal(got, bodyFindings) {
					t.Errorf("%s: got %q, want %q", pattern, got, bodyFindings)
				}
			}
		})
	}
}

// otherModule returns files with the packages w and x in a module of their own,
// which the main one replaces by a directory, or has vendored.
func otherModule(files map[string]string, vendored bool) map[string]string {
	out := map[string]string{}
	at := "dep/"
	if vendored {
		at = "vendor/example.com/dep/"
		out["vendor/modules.txt"] = "# example.com/dep v1.0.0\n## explicit; go 1.27\nexample.com/dep/w\nexample.com/dep/x\n"
	}
	for name, src := range files {
		if strings.HasPrefix(name, "w/") || strings.HasPrefix(name, "x/") {
			name = at + name
		}
		out[name] = strings.NewReplacer("example.com/m/w", "example.com/dep/w", "example.com/m/x", "example.com/dep/x").Replace(src)
	}
	out["go.mod"] += "\nrequire example.com/dep v1.0.0\n"
	if !vendored {
		out["go.mod"] += "\nreplace example.com/dep => ./dep\n"
		out["dep/go.mod"] = "module example.com/dep\n\ngo 1.27\n"
	}
	return out
}

// wElsewhere returns files with the package w in a module of its own that imports x of the
// main one.
func wElsewhere(files map[string]string) map[string]string {
	out := map[string]string{}
	for name, src := range files {
		if strings.HasPrefix(name, "w/") {
			name = "dep/" + name
		}
		out[name] = strings.ReplaceAll(src, "example.com/m/w", "example.com/dep/w")
	}
	out["go.mod"] += "\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ./dep\n"
	out["dep/go.mod"] = "module example.com/dep\n\ngo 1.27\n\nrequire example.com/m v1.0.0\n"
	return out
}

// TestEditBelowAnotherModule edits a package of the main module that one of another module
// imports, about whose functions a asks. Only an edit that can change the answers has a
// computed again.
func TestEditBelowAnotherModule(t *testing.T) {
	for _, tc := range []struct {
		name, old, new string
		computed       int
	}{
		{"comment", "func Quit", "// Quit ends the process.\nfunc Quit", 1},
		{"body", "return 2 * n", "m := n; return 2 * m", 1},
		{"unexported function", "func Quit", "func quit() {}\n\nfunc Quit", 1},
		{"fact", "os.Exit(1)", "os.Getpid()", 2},
		{"constant", "Pair = 2", "Pair = 3", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			files := wElsewhere(bodyTree)
			writeTree(t, dir, files)
			findingsIn(t, dir, cacheDir, "./...")
			edited := strings.Replace(files["x/x.go"], tc.old, tc.new, 1)
			if edited == files["x/x.go"] {
				t.Fatal("the edit changes nothing")
			}
			writeTree(t, dir, map[string]string{"x/x.go": edited})
			_, log := cachetest.Check(t, tc.name, cacheDir, func(cacheDir string) ([]string, string) {
				return findingsIn(t, dir, cacheDir, "./...")
			})
			if n := computed(log); n != tc.computed {
				t.Errorf("the edit computed %d packages, want %d:\n%s", n, tc.computed, log)
			}
		})
	}
}

// TestKnownFactsBelowAnotherModule edits w, so that golyze asks again about x, which only
// the bodies of w refer to. Quit and again call each other, and for such functions the
// facts of the whole package are not those on demand.
func TestKnownFactsBelowAnotherModule(t *testing.T) {
	files := wElsewhere(bodyTree)
	files["x/x.go"] += "\nfunc again(n int) {\n\tif n > 0 {\n\t\tQuit()\n\t}\n\tos.Exit(2)\n}\n"
	files["x/x.go"] = strings.Replace(files["x/x.go"], "os.Exit(1)", "again(0); os.Exit(1)", 1)
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, files)
	run := func(cacheDir string) ([]string, string) { return findingsIn(t, dir, cacheDir, "./...") }
	run(cacheDir)
	writeTree(t, dir, map[string]string{"dep/w/w.go": files["dep/w/w.go"] + "\nfunc added() {}\n"})
	if got, _ := cachetest.Check(t, "edit of w", cacheDir, run); !slices.Equal(got, bodyFindings) {
		t.Errorf("got %q, want %q", got, bodyFindings)
	}
}

// TestBodiesOfAnotherGraph alternates between two states of two modules. In one, a asks about
// w, which imports x, and in the other x imports a. The entry of a from the first state must
// not have a wait for x in the second, where x waits for a.
func TestBodiesOfAnotherGraph(t *testing.T) {
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ./dep\n",
		".golyze.yaml": "rules:\n  govet/lostcancel: error\n",
		"a/a.go": `package a

import (
	"context"

	"example.com/dep/v"
)

const Code = 1

func A(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	if ctx == nil {
		cancel()
	}
	v.T{}.Stop()
}
`,
		"u/u.go":     "package u\n\nimport \"example.com/dep/w\"\n\nfunc U() { w.T{}.Stop() }\n",
		"dep/go.mod": "module example.com/dep\n\ngo 1.27\n\nrequire example.com/m v1.0.0\n",
		"dep/w/w.go": "package w\n\nimport \"example.com/m/x\"\n\ntype T struct{}\n\nfunc (T) Stop() { x.Quit() }\n",
	}
	throughW := map[string]string{
		"dep/v/v.go": "package v\n\nimport \"example.com/dep/w\"\n\ntype T = w.T\n",
		"x/x.go":     "package x\n\nimport \"os\"\n\nfunc Quit() { os.Exit(1) }\n",
	}
	aboveA := map[string]string{
		"dep/v/v.go": "package v\n\ntype T struct{}\n\nfunc (T) Stop() {}\n",
		"x/x.go":     "package x\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/a\"\n)\n\nfunc Quit() { os.Exit(a.Code) }\n",
	}
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, files)
	for i, state := range []map[string]string{aboveA, throughW, aboveA, throughW, aboveA} {
		writeTree(t, dir, state)
		got, log := cachetest.Check(t, fmt.Sprintf("state %d", i), cacheDir, func(cacheDir string) ([]string, string) {
			return findingsIn(t, dir, cacheDir, "./...")
		})
		var want []string
		if i%2 == 0 {
			want = []string{"12 govet/lostcancel", "17 govet/lostcancel"}
		}
		if !slices.Equal(got, want) {
			t.Errorf("state %d: got %q, want %q", i, got, want)
		}
		if i > 1 && computed(log) != 0 {
			t.Errorf("state %d: a known state was computed again:\n%s", i, log)
		}
	}
}

// TestBodyFactsMatchUncached edits only function bodies, in a package that a
// imports and in one that it does not, and alternates between a and the whole
// module. Each run through the cache must report as one without.
func TestBodyFactsMatchUncached(t *testing.T) {
	same := func(files map[string]string) map[string]string { return files }
	for name, place := range map[string]func(map[string]string) map[string]string{
		"in the module": same,
		"in the module, with tests": func(files map[string]string) map[string]string {
			files = maps.Clone(files)
			files["w/w_test.go"] = "package w\n\nimport \"testing\"\n\nfunc TestW(t *testing.T) { Stop() }\n"
			return files
		},
		"in another module": func(files map[string]string) map[string]string { return otherModule(files, false) },
		"vendored":          func(files map[string]string) map[string]string { return otherModule(files, true) },
		"in another module that imports this one": wElsewhere,
	} {
		dir, cacheDir := t.TempDir(), t.TempDir()
		for i, step := range []struct {
			file, old, new string
			// finds is what a has no more, or once more.
			finds string
		}{
			{},
			{"w/w.go", "fmt.Printf(format, args...)", "fmt.Print(len(format), len(args))", "govet/printf"},
			{"x/x.go", "return 2 * n", "println(n); return n", "staticcheck/SA4017"},
			{"w/w.go", "var e *E; return e", "return &E{}", "staticcheck/SA4023"},
			{"w/w.go", "%x.Pair != 0", "%3 == 7", "staticcheck/SA5012"},
			// Only the body of w.Pairs refers to it, no declaration of w.
			{"x/x.go", "Pair = 2", "Pair = 3", "staticcheck/SA5012"},
			{"x/x.go", "os.Exit(1)", "os.Getpid()", ""},
		} {
			src := maps.Clone(bodyTree)
			if step.file != "" {
				src[step.file] = strings.Replace(src[step.file], step.old, step.new, 1)
				if src[step.file] == bodyTree[step.file] {
					t.Fatalf("step %d changes nothing", i)
				}
			}
			for undone, edit := range []map[string]string{src, bodyTree} {
				writeTree(t, dir, place(edit))
				want := slices.Clone(bodyFindings)
				if step.finds != "" && edit[step.file] != bodyTree[step.file] {
					want = slices.DeleteFunc(want, func(s string) bool { return strings.HasSuffix(s, step.finds) })
				} else if edit[step.file] != bodyTree[step.file] {
					want = slices.Insert(want, 4, "18 govet/lostcancel", "21 govet/lostcancel")
				}
				for _, pattern := range []string{"./a", "./..."} {
					run := func(cacheDir string) ([]string, string) { return findingsIn(t, dir, cacheDir, pattern) }
					var got []string
					if undone == 0 {
						got, _ = cachetest.Check(t, pattern, cacheDir, run)
					} else {
						// The first step ran these files on an empty cache.
						got, _ = run(cacheDir)
					}
					if !slices.Equal(got, want) {
						t.Errorf("%s, step %d, %s: got %q, want %q", name, i, pattern, got, want)
					}
				}
			}
		}
	}
}

// TestTestsAddNoBodyFacts has a test that alone makes a method of an interface
// and variables wrappers of Printf, also ones that only an exported
// function calls. Importers do not see the test.
func TestTestsAddNoBodyFacts(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/printf: error\n",
		"w/w.go":       "package w\n\nimport \"fmt\"\n\ntype Logger interface{ Logf(format string, args ...any) }\n\nfunc Errf(format string, args ...any) { fmt.Printf(format, args...) }\n",
		"w/w_test.go":  "package w\n\nimport \"fmt\"\n\ntype std struct{}\n\nfunc (std) Logf(format string, args ...any) { fmt.Printf(format, args...) }\n\nvar _ Logger = std{}\n",
		"u/u.go":       "package u\n\nvar logf = func(string, ...any) {}\n\nfunc Trace(event string, args ...any) { logf(event, args...) }\n\ntype T struct{ out func(string, ...any) }\n\nfunc (t T) Trace(event string, args ...any) { t.out(event, args...) }\n",
		"u/u_test.go":  "package u\n\nimport \"fmt\"\n\nfunc init() {\n\tlogf = func(format string, args ...any) { fmt.Printf(format, args...) }\n\tvar t T\n\tt.out = func(format string, args ...any) { fmt.Printf(format, args...) }\n}\n",
		"h/h.go":       "package h\n\nvar Hook func(format string, args ...any)\n",
		"h/h_test.go":  "package h\n\nimport \"fmt\"\n\nfunc init() { Hook = func(format string, args ...any) { fmt.Printf(format, args...) } }\n",
		"a/a.go": `package a

import (
	"example.com/m/h"
	"example.com/m/u"
	"example.com/m/w"
)

func A(l w.Logger) {
	l.Logf("%d", "x")
	w.Errf("%d", "x")
	h.Hook("%d", "x")
	u.Trace("in", 1)
	u.T{}.Trace("in", 1)
}
`,
	})
	want := []string{"11 govet/printf"}
	for _, pattern := range []string{"./a", "./..."} {
		if got, _ := findingsIn(t, dir, "", pattern); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", pattern, got, want)
		}
	}
}

// TestGoRuleWithModuleBodyFacts has a Go rule that reports the calls after which
// ctrlflow sees the end of the function.
func TestGoRuleWithModuleBodyFacts(t *testing.T) {
	useGoRules(t, &analysis.Analyzer{
		Name: "ends", Doc: "ends", Requires: []*analysis.Analyzer{ctrlflow.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			flow := pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs)
			for _, f := range pass.Files {
				ast.Inspect(f, func(n ast.Node) bool {
					if c, ok := n.(*ast.CallExpr); ok {
						if fn, ok := typeutil.Callee(pass.TypesInfo, c).(*types.Func); ok && flow.NoReturn(fn) {
							pass.Reportf(c.Pos(), "%s never returns", fn.Name())
						}
					}
					return true
				})
			}
			return nil, nil
		},
	})
	dir := t.TempDir()
	writeTree(t, dir, bodyTree)
	writeTree(t, dir, map[string]string{".golyze.yaml": "rules:\n  local/ends: error\n"})
	for _, pattern := range []string{"./a", "./..."} {
		if got, _ := findingsIn(t, dir, "", pattern); !slices.Equal(got, []string{"20 local/ends"}) {
			t.Errorf("%s: got %q", pattern, got)
		}
	}
}
