package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/analysis/facts/purity"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/rulescan"
)

// TestFunctionFacts edits a package that others import so that a function of it has another
// fact. Only the packages that call the function are checked again, and find what a run
// without a cache finds.
func TestFunctionFacts(t *testing.T) {
	const a = `package a

import "fmt"

func Sum(x, y int) int { println(); return x + y }

func Stop() { println() }

func Log(format string, args ...any) { fmt.Println(len(args)) }

type T int

func (t T) Sum() int { println(); return int(t) }

func helper() { println() }

func Other() {}
`
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA4017: error\n  govet/lostcancel: error\n  govet/printf: error\n",
		"a/a.go":       a,
		"sum/s.go":     "package sum\n\nimport \"example.com/m/a\"\n\nfunc F() { a.Sum(1, 2) }\n",
		"stop/s.go": `package stop

import (
	"context"

	"example.com/m/a"
)

func End() { a.Stop() }

func F(x bool) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	if x {
		a.Stop()
	} else {
		cancel()
	}
	return ctx
}
`,
		"stop2/s.go": `package stop2

import (
	"context"

	"example.com/m/stop"
)

func F(x bool) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	if x {
		stop.End()
	} else {
		cancel()
	}
	return ctx
}
`,
		"log/l.go":    "package log\n\nimport \"example.com/m/a\"\n\nfunc F() { a.Log(\"%d\", \"x\") }\n",
		"held/h.go":   "package held\n\nimport \"example.com/m/a\"\n\nvar V struct{ a.T }\n",
		"method/m.go": "package method\n\nimport \"example.com/m/held\"\n\nfunc F() { held.V.Sum() }\n",
		"other/o.go":  "package other\n\nimport \"example.com/m/a\"\n\nfunc F() { a.Other() }\n",
	}
	const lost = "lostcancel" // two in each of stop and stop2
	for _, tc := range []struct {
		name, old, new string
		computed       int
		want           []string // part of each finding after the edit
	}{
		{"pure function added", "func Other", "func Added(x int) int { return x + 1 }\n\nfunc Other", 1, []string{lost, lost, lost, lost}},
		{"function that never returns added", "func Other", "func Added() { panic(1) }\n\nfunc Other", 1, []string{lost, lost, lost, lost}},
		{"unexported function", "func helper() { println()", "func helper() { panic(1)", 1, []string{lost, lost, lost, lost}},
		{"pure", "int { println(); return x", "int { return x", 2, []string{"Sum doesn't have side effects", lost, lost, lost, lost}},
		{"never returns", "func Stop() { println()", "func Stop() { panic(1)", 3, nil},
		{"printf wrapper", "fmt.Println(len(args))", "fmt.Printf(format, args...)", 2, []string{"Log format %d", lost, lost, lost, lost}},
		{"promoted method", "int { println(); return int(t)", "int { return int(t) + 1", 3, []string{"Sum doesn't have side effects", lost, lost, lost, lost}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, files)
			run := func(cacheDir string) ([]string, string) {
				t.Helper()
				cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
				if err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &out})
				if err != nil {
					t.Fatal(err)
				}
				var lines []string
				for _, is := range res.Issues {
					lines = append(lines, is.Rule+": "+is.Text)
				}
				slices.Sort(lines)
				return lines, out.String()
			}
			run(cacheDir)
			edited := strings.Replace(a, tc.old, tc.new, 1)
			if edited == a {
				t.Fatal("no edit")
			}
			writeTree(t, dir, map[string]string{"a/a.go": edited})
			found, log := cachetest.Check(t, tc.name, cacheDir, run)
			for _, want := range tc.want {
				i := slices.IndexFunc(found, func(s string) bool { return strings.Contains(s, want) })
				if i < 0 {
					t.Errorf("no finding with %q", want)
					continue
				}
				found = slices.Delete(slices.Clone(found), i, i+1)
			}
			if len(found) > 0 {
				t.Errorf("not expected: %q", found)
			}
			if n := computed(log); n != tc.computed {
				t.Errorf("the edit computed %d packages, want %d:\n%s", n, tc.computed, log)
			}
			writeTree(t, dir, files)
			cachetest.Check(t, tc.name+", undone", cacheDir, run)
		})
	}
}

// TestListedPureFunctions has a Go rule that lists all pure functions, also of packages that
// the analyzed one does not refer to.
func TestListedPureFunctions(t *testing.T) {
	t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
	rule := sayRule(func(pass *analysis.Pass) string {
		var names []string
		for fn := range pass.ResultOf[purity.Analyzer].(purity.Result) {
			if strings.HasPrefix(fn.Pkg().Path(), "example.com") {
				names = append(names, fn.FullName())
			}
		}
		slices.Sort(names)
		return strings.Join(names, " ")
	})
	rule.Requires = []*analysis.Analyzer{purity.Analyzer}
	GoRules, GoRulesFollow, IsWorker = []*analysis.Analyzer{rule}, rulescan.Follows{Facts: true, Imports: true}, true
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/facts: error\n",
		"a/a.go":       "package a\n\nfunc A(x int) int { println(); return x + 1 }\n\nfunc B() {}\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc B() { a.B() }\n",
		"c/c.go":       "package c\n\nimport \"example.com/m/b\"\n\nfunc C() { b.B() }\n",
	})
	run := func(cacheDir string) ([]string, string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &out})
		if err != nil {
			t.Fatal(err)
		}
		var lines []string
		for _, is := range res.Issues {
			lines = append(lines, is.Text)
		}
		slices.Sort(lines)
		return lines, out.String()
	}
	run(cacheDir)
	writeTree(t, dir, map[string]string{"a/a.go": "package a\n\nfunc A(x int) int { return x + 1 }\n\nfunc B() {}\n"})
	found, _ := cachetest.Check(t, "pure", cacheDir, run)
	if !slices.ContainsFunc(found, func(s string) bool { return strings.HasPrefix(s, "c: example.com/m/a.A") }) {
		t.Errorf("c does not see the function: %q", found)
	}
}
