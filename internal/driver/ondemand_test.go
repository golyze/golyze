package driver

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/objectpath"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/stdfacts"
)

// TestFactsOnDemand asks about every exported function of bodyShapes from another
// module, and wants the facts that the analysis of the whole package gives.
func TestFactsOnDemand(t *testing.T) {
	dir := t.TempDir()
	for name, src := range shapeFiles {
		writeFile(t, filepath.Join(dir, "dep", name), src)
	}
	writeFile(t, filepath.Join(dir, "asker", "go.mod"), "module example.com/asker\n\ngo 1.27\n\nrequire example.com/m v0.0.0\n\nreplace example.com/m => ../dep\n")
	writeFile(t, filepath.Join(dir, "asker", "a.go"), "package asker\n\nimport (\n\t_ \"example.com/m/below\"\n\t_ \"example.com/m/dot\"\n\t_ \"example.com/m/onlyvar\"\n\t_ \"example.com/m/printer\"\n\t_ \"example.com/m/shapes\"\n)\n")
	want, _ := factsOf(t, filepath.Join(dir, "dep"), "./...", false)

	for _, shipped := range []bool{true, false} {
		t.Run(fmt.Sprintf("shipped=%t", shipped), func(t *testing.T) { testFactsOnDemand(t, dir, want, shipped, false) })
	}
	t.Run("stored types", func(t *testing.T) { testFactsOnDemand(t, dir, want, true, true) })
}

// testFactsOnDemand does so with the facts that golyze ships about the standard
// library, or without, and with the types of the other module from an earlier run.
func testFactsOnDemand(t *testing.T, dir string, want map[string]map[string]bool, shipped, fromStore bool) {
	g, err := load.Load(load.Options{Dir: filepath.Join(dir, "asker"), Patterns: []string{"."}, CgoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var stored *StoredTypes
	if fromStore {
		var gets func() int
		stored, gets = storeTypes(t, g, "example.com/m/", bodyAnalyzers)
		defer func() {
			if gets() < 4 {
				t.Errorf("the types of %d packages were read, want 4 or more", gets())
			}
		}()
	}
	var mu sync.Mutex
	got := map[string]map[string]bool{}
	for _, a := range bodyAnalyzers {
		run := a.Run
		defer func() { a.Run = run }()
		a.Run = func(pass *analysis.Pass) (any, error) {
			if pass.Pkg.Path() == "example.com/asker" {
				for _, imp := range pass.Pkg.Imports() {
					for _, obj := range objectsOf(imp) {
						fact := reflect.New(reflect.TypeOf(a.FactTypes[0]).Elem()).Interface().(analysis.Fact)
						if !pass.ImportObjectFact(obj, fact) {
							continue
						}
						path, err := objectpath.For(obj)
						if err != nil {
							return nil, err
						}
						if s := readFact(imp, gobFact{Analyzer: a.Name, Object: path, Fact: fact}); s != "" {
							mu.Lock()
							if got[imp.Path()] == nil {
								got[imp.Path()] = map[string]bool{}
							}
							got[imp.Path()][s] = true
							mu.Unlock()
						}
					}
				}
			}
			return run(pass)
		}
	}
	all := registerAll()
	bundle, err := stdfacts.Load(stdfacts.Key(g.Toolchain, g.GoEnv, nil), all)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	res := Run(g, Options{
		Fset: token.NewFileSet(), Roots: g.Roots, Analyzers: bodyAnalyzers, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]), Prune: true, StoredTypes: stored,
		StdFacts: func(p *load.Package) ([]byte, bool) {
			if bundle == nil || !shipped {
				return nil, false
			}
			b, ok := bundle.Packages[p.PkgPath]
			return b, ok
		},
		Finished: func(f Finished) {
			for _, p := range f.Asked {
				asked = append(asked, p.PkgPath)
			}
		},
	})
	for _, err := range res.Errors {
		t.Error(err)
	}
	n := 0
	for path, facts := range want {
		n += len(facts)
		for f := range facts {
			if fromStore && strings.Contains(f, "example.com/m/printer.std)") {
				continue // importers cannot refer to this type
			}
			if !got[path][f] {
				t.Errorf("%s: lost: %s", path, f)
			}
		}
		for f := range got[path] {
			if !facts[f] {
				t.Errorf("%s: wrong: %s", path, f)
			}
		}
	}
	if n < 60 {
		t.Errorf("%d facts were compared, want 60 or more", n)
	}
	slices.Sort(asked)
	if want := []string{"example.com/m/below", "example.com/m/dot", "example.com/m/onlyvar", "example.com/m/printer", "example.com/m/shapes"}; !slices.Equal(asked, want) {
		t.Errorf("the entry of the asker depends on the bodies of %q, want %q", asked, want)
	}
}

// objectsOf has what importers of pkg can ask about: its exported functions and
// variables, and the methods, fields and parameters of what it exports.
func objectsOf(pkg *types.Package) []types.Object {
	found := map[types.Object]bool{}
	function := func(fn *types.Func) {
		found[fn] = true
		for p := range fn.Signature().Params().Variables() {
			found[p] = true
		}
	}
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if _, isType := obj.(*types.TypeName); !isType && !obj.Exported() {
			continue
		}
		switch obj := obj.(type) {
		case *types.Func:
			function(obj)
		case *types.Var:
			found[obj] = true
		case *types.TypeName:
			if named, ok := obj.Type().(*types.Named); ok {
				for m := range named.Methods() {
					function(m)
				}
				switch t := named.Underlying().(type) {
				case *types.Interface:
					for m := range t.ExplicitMethods() {
						function(m)
					}
				case *types.Struct:
					for f := range t.Fields() {
						found[f] = true
					}
				}
			}
		}
	}
	return slices.SortedFunc(maps.Keys(found), func(a, b types.Object) int { return strings.Compare(fmt.Sprint(a.Pos()), fmt.Sprint(b.Pos())) })
}

func writeFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}
