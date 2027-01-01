package engine

import (
	"fmt"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/packages"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// exactTree has a module m whose packages call a dependency in another module
// in ways that rules judge by facts golyze does not compute there: a wrapper of
// Printf, functions that never return, are pure, never return nil, or need an
// even number of arguments. b sees all of it through a, too.
var exactTree = map[string]string{
	"dep/go.mod": "module example.com/dep\n\ngo 1.27\n",
	"dep/d.go": `package d

import (
	"fmt"
	"os"
	"strings"
)

type T struct{ N int }

func (*T) Error() string { return "" }

func Logf(format string, args ...any) { fmt.Printf(format, args...) }

func Fatal() { os.Exit(1) }

func Pure(x int) int { return x + 1 }

func NeverNil() error { var t *T; return t }

func Pairs(s ...string) { fmt.Println(strings.NewReplacer(s...)) }
`,
	"m/go.mod": "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
	"m/a/a.go": `package a

import (
	"context"
	"fmt"

	d "example.com/dep"
)

func Stop() { d.Fatal() }

func Logf(format string, args ...any) { d.Logf(format, args...) }

func Cancel(ctx context.Context, x bool) {
	_, cancel := context.WithCancel(ctx)
	if x {
		d.Fatal()
		return
	}
	cancel()
}

func Use(t *d.T) int {
	if t != nil {
		d.Fatal()
	}
	if t != nil {
		return 2
	}
	d.Logf("%d", "x")
	fmt.Printf("%d", "x")
	d.Pure(1)
	d.Pairs("one")
	if d.NeverNil() == nil {
		return 1
	}
	return t.N
}
`,
	"m/b/b.go": `package b

import (
	"context"
	"os"

	d "example.com/dep"
	"example.com/m/a"
)

func Cancel(ctx context.Context, x bool) {
	_, cancel := context.WithCancel(ctx)
	if x {
		a.Stop()
		return
	}
	cancel()
}

func Exit(ctx context.Context, x bool) {
	_, cancel := context.WithCancel(ctx)
	if x {
		os.Exit(1)
		return
	}
	cancel()
}

func Use(t *d.T) int {
	if t == nil {
		a.Stop()
	}
	a.Logf("%d", "x")
	return a.Use(t)
}
`,
}

// allFindings is lintTree with the findings of a comparison.
func allFindings(t *testing.T, dir, cacheDir string) ([]string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &log, Compare: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range res.Errors {
		t.Error(err)
	}
	var out []string
	for _, is := range res.Issues {
		out = append(out, fmt.Sprintf("%s:%d:%d %s %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
	}
	slices.Sort(out)
	return out, log.String()
}

// ssaRule exports the number of blocks in the SSA form of each function, which
// depends on whether the functions it calls return, and reports per file what
// it reads about the functions that the file uses.
func ssaRule(name string) *analysis.Analyzer {
	return &analysis.Analyzer{
		Name: name, Doc: name, FactTypes: []analysis.Fact{new(codedFact)},
		Requires: []*analysis.Analyzer{buildssa.Analyzer, ctrlflow.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			flow := pass.ResultOf[ctrlflow.Analyzer].(*ctrlflow.CFGs)
			for _, fn := range pass.ResultOf[buildssa.Analyzer].(*buildssa.SSA).SrcFuncs {
				if obj, ok := fn.Object().(*types.Func); ok {
					pass.ExportObjectFact(obj, &codedFact{fmt.Sprintf("%d blocks, returns=%v", len(fn.Blocks), !flow.NoReturn(obj))})
				}
			}
			for _, f := range pass.Files {
				var notes []string
				for id, obj := range pass.TypesInfo.Uses {
					fn, ok := obj.(*types.Func)
					if fact := new(codedFact); ok && f.Pos() <= id.Pos() && id.Pos() < f.End() && pass.ImportObjectFact(fn, fact) {
						notes = append(notes, fmt.Sprintf("%s: %s", fn.FullName(), fact.note))
					}
				}
				slices.Sort(notes)
				pass.Reportf(f.Name.Pos(), "%s", strings.Join(slices.Compact(notes), "; "))
			}
			return nil, nil
		},
	}
}

// useGoRules makes golyze one that is built with the rules, until the test ends.
func useGoRules(t *testing.T, rules ...*analysis.Analyzer) {
	t.Cleanup(func() {
		GoRules, IsWorker = nil, false
		linters.Replace("local")
	})
	GoRules, IsWorker = rules, true
}

// builtIn are the linters of golyze itself. Those of the process also have the Go rules of
// each test before this one.
func builtIn() []*linters.Linter {
	return slices.DeleteFunc(linters.All(), func(l *linters.Linter) bool { return l.Name == "local" })
}

// rulesOfLinters turns on, under rules, every built-in rule of the linters that pick takes.
func rulesOfLinters(pick func(linter string) bool) string {
	var out strings.Builder
	out.WriteString("rules:\n")
	for _, l := range builtIn() {
		for _, chk := range l.Checks {
			if pick(l.Name) && !chk.AlwaysOn {
				fmt.Fprintf(&out, "  %s: error\n", chk.ID())
			}
		}
	}
	return out.String()
}

// TestFindingsWithoutOtherRules enables every built-in rule, alone and next to
// rules that need every body of the dependencies: the findings of the others
// must stay the same, on an empty cache, after an edit that leaves the
// dependency to the cache, and after one that also leaves a linted package to
// it.
func TestFindingsWithoutOtherRules(t *testing.T) {
	nothing := &analysis.Analyzer{Name: "nothing", Doc: "nothing", FactTypes: []analysis.Fact{new(lossyFact)}, Run: func(*analysis.Pass) (any, error) { return nil, nil }}
	useGoRules(t, nothing, ssaRule("ssa"))
	builtin := rulesOfLinters(func(linter string) bool { return linter != "golyze" })
	// of returns the findings of one rule and of all others after each edit.
	edits := []string{"", "a/a.go", "b/b.go"}
	of := func(t *testing.T, rule string) (own, others [][]string) {
		root := t.TempDir()
		writeTree(t, root, exactTree)
		dir, cacheDir := filepath.Join(root, "m"), t.TempDir()
		rules := builtin
		if rule != "" {
			rules += "  " + rule + ": error\n"
		}
		writeTree(t, dir, map[string]string{".golyze.yaml": rules})
		for _, file := range edits {
			if file != "" {
				writeTree(t, dir, map[string]string{file: exactTree["m/"+file] + "\nvar edited int\n"})
			}
			lint := func(cacheDir string) ([]string, string) { return allFindings(t, dir, cacheDir) }
			if rule == "" {
				found, _ := cachetest.Check(t, "edit of "+file, cacheDir, lint)
				others = append(others, found)
				continue
			}
			var mine, rest []string
			found, _ := lint(cacheDir)
			for _, s := range found {
				if strings.Contains(s, " "+rule+" ") {
					mine = append(mine, s)
				} else {
					rest = append(rest, s)
				}
			}
			own, others = append(own, mine), append(others, rest)
		}
		return own, others
	}
	_, want := of(t, "")
	all := strings.Join(want[0], "\n")
	for _, s := range []string{"fmt.Printf format %d", "Logf format", "impossible condition", "SA4017", "SA4023", "SA5012"} {
		if !strings.Contains(all, s) {
			t.Errorf("no finding with %q in:\n%s", s, all)
		}
	}
	if strings.Contains(all, "govet/lostcancel") {
		t.Errorf("a finding after a call that never returns, which a fact about the dependency tells, in:\n%s", all)
	}
	for _, rule := range []string{"local/nothing", "local/ssa"} {
		t.Run(rule, func(t *testing.T) {
			own, others := of(t, rule)
			for i, got := range others {
				// No edit changes what the rule reports, and the first run has an empty cache.
				if !slices.Equal(own[i], own[0]) {
					t.Errorf("edit of %q: %s reports %q, and %q before", edits[i], rule, own[i], own[0])
				}
				for _, s := range got {
					if !slices.Contains(want[i], s) {
						t.Errorf("edit of %q: only with %s: %s", edits[i], rule, s)
					}
				}
				for _, s := range want[i] {
					if !slices.Contains(got, s) {
						t.Errorf("edit of %q: only without %s: %s", edits[i], rule, s)
					}
				}
			}
		})
	}
}

// TestGoRuleFactsAreExact compares what a Go rule reads about the packages of
// the module, a dependency and the standard library with what it reads under
// the x/tools driver, also where the build has no standard library facts.
func TestGoRuleFactsAreExact(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, exactTree)
	dir := filepath.Join(root, "m")
	pkgs, err := packages.Load(&packages.Config{Dir: dir, Mode: packages.LoadAllSyntax | packages.NeedModule}, "./...")
	if err != nil {
		t.Fatal(err)
	}
	graph, err := checker.Analyze([]*analysis.Analyzer{ssaRule("ssa")}, pkgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, act := range graph.Roots {
		if act.Err != nil {
			t.Fatal(act.Err)
		}
		for _, d := range act.Diagnostics {
			want = append(want, d.Message)
		}
	}
	slices.Sort(want)
	for _, s := range []string{"example.com/m/a.Stop: 1 blocks, returns=false", "example.com/dep.Logf: 1 blocks, returns=true", "fmt.Printf: "} {
		if !strings.Contains(strings.Join(want, "\n"), s) {
			t.Fatalf("the x/tools driver has no %q in:\n%s", s, strings.Join(want, "\n"))
		}
	}
	useGoRules(t, ssaRule("ssa"))
	for _, shipped := range []string{"", "off"} {
		t.Setenv("GOLYZE_STDFACTS", shipped)
		// govet's nilness builds the same SSA form from other facts.
		govet := rulesOfLinters(func(linter string) bool { return linter == "govet" })
		for _, others := range []string{"rules:\n", "extends: [golyze:recommended]\nrules:\n", "extends: [golyze:recommended]\n" + govet} {
			writeTree(t, dir, map[string]string{".golyze.yaml": others + "  local/ssa: error\n"})
			found, log := allFindings(t, dir, "")
			var got []string
			for _, s := range found {
				if _, msg, ok := strings.Cut(s, " local/ssa "); ok {
					got = append(got, msg)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("GOLYZE_STDFACTS=%s, %q:\n%s\nwith the x/tools driver:\n%s\nfound:\n%s\n%s", shipped, others, strings.Join(got, "\n"), strings.Join(want, "\n"), strings.Join(found, "\n"), log)
			}
		}
	}
}
