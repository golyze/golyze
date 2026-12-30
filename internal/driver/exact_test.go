package driver

import (
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"honnef.co/go/tools/analysis/facts/purity"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

type exactFact struct{}

func (*exactFact) AFact() {}

// TestExactCopiesShare checks which package has the SSA form built twice: only
// a linted one that calls a function of a dependency that never returns, which
// a rule with facts sees and another rule does not.
func TestExactCopiesShare(t *testing.T) {
	dir := t.TempDir()
	pkg := func(name, src string, imports ...*load.Package) *load.Package {
		path := filepath.Join(dir, name+".go")
		if err := os.WriteFile(path, []byte("package "+name+"\n"+src), 0o644); err != nil {
			t.Fatal(err)
		}
		p := &load.Package{ID: name, PkgPath: name, Name: name, ImportMap: map[string]string{}, Imports: imports, Sources: []string{path}}
		for _, d := range imports {
			p.ImportMap[d.PkgPath] = d.ID
		}
		return p
	}
	// Functions that call each other get no fact when a linted package asks for one.
	dep := pkg("dep", "func Stop() { stop(); panic(1) }\nfunc stop() { Stop() }\nfunc Go() {}\n")
	same := pkg("same", "import \"dep\"\nfunc F() { dep.Go(); println() }\n", dep)
	differs := pkg("differs", "import \"dep\"\nfunc F(x bool) { if x { dep.Stop() }; println() }\n", dep)

	var mu sync.Mutex
	built, blocks := map[string]int{}, map[string]int{}
	ssa := *buildssa.Analyzer
	ssa.Run = func(pass *analysis.Pass) (any, error) {
		mu.Lock()
		built[pass.Pkg.Name()]++
		mu.Unlock()
		return buildssa.Analyzer.Run(pass)
	}
	rule := func(name string, facts ...analysis.Fact) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Requires: []*analysis.Analyzer{&ssa}, FactTypes: facts, Run: func(pass *analysis.Pass) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			for _, fn := range pass.ResultOf[&ssa].(*buildssa.SSA).SrcFuncs {
				if fn.Name() == "F" {
					// The block that calls Stop leads on only if Stop returns.
					edges := 0
					for _, b := range fn.Blocks {
						edges += len(b.Succs)
					}
					blocks[name+" "+pass.Pkg.Name()] = edges
				}
			}
			return nil, nil
		}}
	}
	g := &load.Graph{ByID: map[string]*load.Package{"dep": dep, "same": same, "differs": differs}, Roots: []*load.Package{same, differs}}
	res := Run(g, Options{Fset: token.NewFileSet(), Roots: g.Roots, Analyzers: []*analysis.Analyzer{rule("exact", new(exactFact)), rule("other")}})
	if len(res.Errors) > 0 {
		t.Fatal(res.Errors)
	}
	if want := map[string]int{"dep": 1, "same": 1, "differs": 2}; !maps.Equal(built, want) {
		t.Errorf("the SSA form was built %v times, want %v", built, want)
	}
	if want := map[string]int{"exact same": 0, "other same": 0, "exact differs": 2, "other differs": 3}; !maps.Equal(blocks, want) {
		t.Errorf("the rules saw %v edges, want %v", blocks, want)
	}
}

// TestExactCopies checks what runs on dependencies next to an analyzer that
// needs every body: nothing that does not run there for its own sake, but
// copies of what the analyzer takes, each after its original in a closure.
func TestExactCopies(t *testing.T) {
	rule := &analysis.Analyzer{Name: "rule", FactTypes: []analysis.Fact{new(exactFact)}, Requires: []*analysis.Analyzer{buildssa.Analyzer}}
	over := &analysis.Analyzer{Name: "over", Requires: []*analysis.Analyzer{rule, buildssa.Analyzer}}
	other := &analysis.Analyzer{Name: "other", Requires: []*analysis.Analyzer{buildssa.Analyzer, purity.Lazy}}
	x := newExactCopies([]*analysis.Analyzer{over, other})
	if got := x.requirement(over, buildssa.Analyzer); got != x.requirement(rule, buildssa.Analyzer) || got == buildssa.Analyzer {
		t.Error("a rule and the one it requires must take the same SSA form, which is not the original's")
	}
	if x.requirement(other, buildssa.Analyzer) != buildssa.Analyzer {
		t.Error("an analyzer without facts of its own must take the original")
	}
	all := x.closure([]*analysis.Analyzer{over, other})
	for c, orig := range x.origOf {
		if i, j := slices.Index(all, orig), slices.Index(all, c); i < 0 || j < i {
			t.Errorf("%s is at %d and its copy at %d", orig.Name, i, j)
		}
	}
	plan := planDeps(x, x.closure(factsAmong(all)))
	if plan.mode != check.ModeFull || !slices.Contains(plan.run, rule) {
		t.Errorf("the rule does not run on every body: %v", names(plan.run))
	}
	for _, a := range []*analysis.Analyzer{ctrlflow.Analyzer, buildssa.Analyzer, purity.Lazy} {
		if slices.Contains(plan.run, a) {
			t.Errorf("%s runs on dependencies: %v", a.Name, names(plan.run))
		}
	}
}

func names(analyzers []*analysis.Analyzer) (out []string) {
	for _, a := range analyzers {
		out = append(out, a.Name)
	}
	return out
}
