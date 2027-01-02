package staticcheck

import (
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/checker"
	"golang.org/x/tools/go/packages"
	"honnef.co/go/tools/analysis/facts/purity"
	"honnef.co/go/tools/quickfix"
	"honnef.co/go/tools/simple"
	"honnef.co/go/tools/staticcheck"
	"honnef.co/go/tools/stylecheck"

	"github.com/golyze/golyze/internal/readers"
	"github.com/golyze/golyze/internal/third_party/staticcheck/buildir"
)

// TestSkippedBodies compares what the checks find with and without the IR of the bodies
// that they get none of.
func TestSkippedBodies(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the checks on all test data")
	}
	pkgs := needsPackages(t)
	t.Run("generated", func(t *testing.T) { testGenerated(t, pkgs) })
	t.Run("needs", func(t *testing.T) { testNeeds(t, pkgs) })
}

// testNeeds runs each check that says which functions it needs on the IR of all
// functions, and looks for findings in those that needs.go leaves out for it.
func testNeeds(t *testing.T, pkgs []*packages.Package) {
	told := []*analysis.Analyzer{purity.Lazy}
	for _, a := range slices.Concat(staticcheck.Analyzers, simple.Analyzers, stylecheck.Analyzers, quickfix.Analyzers) {
		if l := readersFor(a.Analyzer); len(l) > 0 && !slices.ContainsFunc(l, func(r *analysis.Analyzer) bool { return !buildir.Told(r) }) {
			told = append(told, a.Analyzer)
		}
	}
	if len(told) < 20 {
		t.Fatalf("%d checks say what they need", len(told))
	}
	roots := map[*types.Package]bool{}
	for _, p := range pkgs {
		roots[p.Types] = true
	}
	type key struct {
		pkg   *types.Package
		check *analysis.Analyzer
	}
	var mu sync.Mutex
	skipped := map[key][]*ast.FuncDecl{}
	build := buildir.Analyzer.Run
	defer func() { buildir.Analyzer.Run = build }()
	buildir.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		all, err := build(pass)
		if err != nil || !roots[pass.Pkg] {
			return all, err
		}
		for _, a := range told {
			p := *pass
			p.ResultOf = maps.Clone(pass.ResultOf)
			readers.Tell(p.ResultOf, p.Analyzer, readersFor(a))
			some, err := build(&p)
			if err != nil {
				return nil, err
			}
			p.ResultOf = map[*analysis.Analyzer]any{buildir.Analyzer: some}
			built := map[token.Pos]bool{}
			for _, fn := range buildir.SrcFuncs(&p) {
				if fd, ok := fn.Syntax().(*ast.FuncDecl); ok && fd.Body != nil {
					built[fd.Pos()] = true
				}
			}
			mu.Lock()
			for _, f := range pass.Files {
				for _, d := range f.Decls {
					if fd, ok := d.(*ast.FuncDecl); ok && !built[fd.Pos()] {
						skipped[key{pass.Pkg, a}] = append(skipped[key{pass.Pkg, a}], fd)
					}
				}
			}
			mu.Unlock()
		}
		return all, nil
	}
	graph, err := checker.Analyze(told, pkgs, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]map[string]int{} // the findings on each line of the variants
	for _, act := range graph.Roots {
		if act.Err != nil {
			t.Errorf("%s: %v", act, act.Err)
			continue
		}
		in := func(pos token.Pos, what string) {
			for _, fd := range skipped[key{act.Package.Types, act.Analyzer}] {
				if fd.Pos() <= pos && pos < fd.End() {
					t.Errorf("%s: %s: %s, but needs.go leaves out %s", act.Package.Fset.Position(pos), act.Analyzer.Name, what, fd.Name.Name)
				}
			}
		}
		for _, d := range act.Diagnostics {
			in(d.Pos, d.Message)
			line := act.Package.Fset.Position(d.Pos)
			at := filepath.Base(line.Filename) + ":" + strconv.Itoa(line.Line)
			if found[at] == nil {
				found[at] = map[string]int{}
			}
			found[at][act.Analyzer.Name]++
		}
		if act.Analyzer == purity.Lazy {
			for _, f := range act.AllObjectFacts() {
				if f.Object.Pkg() == act.Package.Types {
					in(f.Object.Pos(), "it is pure")
				}
			}
		}
	}
	checkWants(t, found)
}

// checkWants compares the findings in testdata/needs with its comments, so that each of its
// functions is known to have what it is there for.
func checkWants(t *testing.T, found map[string]map[string]int) {
	src, err := os.ReadFile(filepath.Join("testdata", "needs", "needs.go"))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(src), "\n") {
		want := map[string]int{}
		if _, names, ok := strings.Cut(line, "// want "); ok {
			for _, name := range strings.Fields(names) {
				want[name]++
			}
		}
		at := "needs.go:" + strconv.Itoa(i+1)
		if !maps.Equal(found[at], want) {
			t.Errorf("%s: found %v, want %v", at, found[at], want)
		}
	}
}

// needsPackages loads testdata/needs and the test data of all checks, upstream's and that
// of golyze, without the packages that need others than the standard library.
func needsPackages(t *testing.T) (out []*packages.Package) {
	tmp := t.TempDir()
	dirs, err := filepath.Glob(filepath.Join(upstreamDir(t), "*", "*", "testdata", "go1*"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := filepath.Glob(filepath.Join("testdata", "*", "go1*"))
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]bool{"go1.27": true}
	for _, dir := range dirs {
		version := filepath.Base(dir)
		versions[version] = true
		check := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		if err := os.CopyFS(filepath.Join(tmp, version, check), os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range own {
		version := filepath.Base(dir)
		versions[version] = true
		if err := os.CopyFS(filepath.Join(tmp, version, "golyze", filepath.Base(filepath.Dir(dir))), os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.CopyFS(filepath.Join(tmp, "go1.27", "needs"), os.DirFS(filepath.Join("testdata", "needs"))); err != nil {
		t.Fatal(err)
	}
	// One load of a workspace has the standard library once for all versions, which takes
	// most of the time of a load and of the checks.
	work, patterns := "go 1.27\n", []string{}
	for _, version := range slices.Sorted(maps.Keys(versions)) {
		mod := "module example.com/" + version + "\n\ngo " + strings.TrimPrefix(version, "go") + "\n"
		if err := os.WriteFile(filepath.Join(tmp, version, "go.mod"), []byte(mod), 0o644); err != nil {
			t.Fatal(err)
		}
		work += "\nuse ./" + version
		patterns = append(patterns, "./"+version+"/...")
	}
	if err := os.WriteFile(filepath.Join(tmp, "go.work"), []byte(work+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pkgs, err := packages.Load(&packages.Config{
		Dir:  tmp,
		Mode: packages.LoadAllSyntax | packages.NeedModule,
		Env:  append(os.Environ(), "GOPROXY=off", "GOFLAGS=", "GOWORK="+filepath.Join(tmp, "go.work")),
	}, patterns...)
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string]int{}
	for _, p := range pkgs {
		if len(p.Errors) == 0 && !p.IllTyped {
			out = append(out, p)
			loaded["go"+p.Module.GoVersion]++
		} else if strings.HasSuffix(p.PkgPath, "/needs") {
			t.Fatal(p.Errors)
		}
	}
	t.Logf("%d of %d packages: %v", len(out), len(pkgs), loaded)
	return out
}
