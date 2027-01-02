package driver

import (
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/deepequalerrors"

	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/third_party/xtools/printf"
)

// storeTypes runs analyzers on the roots of g, as after an edit of them, and returns the
// types that this keeps of the packages below path. gets counts how often they are read.
func storeTypes(t *testing.T, g *load.Graph, path string, analyzers []*analysis.Analyzer) (stored *StoredTypes, gets func() int) {
	t.Helper()
	type entry struct {
		export  []byte
		against []*load.Package
	}
	var mu sync.Mutex
	kept, read := map[string]entry{}, 0
	stored = &StoredTypes{
		Fixed: func(p *load.Package) bool { return strings.HasPrefix(p.PkgPath, path) },
		Get: func(p *load.Package) ([]byte, []*load.Package, bool) {
			mu.Lock()
			defer mu.Unlock()
			e, ok := kept[p.ID]
			if ok {
				read++
			}
			return e.export, e.against, ok
		},
		Put: func(p *load.Package, export []byte, against []*load.Package) {
			mu.Lock()
			defer mu.Unlock()
			kept[p.ID] = entry{export, against}
		},
	}
	res := Run(g, Options{
		Fset: token.NewFileSet(), Roots: g.Roots, Analyzers: analyzers, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]), Prune: true,
		Facts: func(p *load.Package) ([]byte, bool) { return nil, true }, StoredTypes: stored,
	})
	for _, err := range res.Errors {
		t.Fatal(err)
	}
	if len(kept) == 0 {
		t.Fatal("no types were kept")
	}
	return stored, func() int { return read }
}

// TestStoredErrorTypes runs a rule that compares a type with the interface of error by
// pointer, on types from the source and on those of an earlier run.
func TestStoredErrorTypes(t *testing.T) {
	dir := t.TempDir()
	padding := strings.Repeat("// More source than export data, or the types are not stored.\n", 50)
	writeFile(t, filepath.Join(dir, "dep", "go.mod"), "module example.com/dep\n\ngo 1.27\n")
	writeFile(t, filepath.Join(dir, "dep", "dep.go"), `package dep

type Plain error
type Of Plain
type Own interface{ Error() string }
type More interface{ error }
type In struct{ Err []Plain }
type G[T any] error
type hidden error

func Hidden() hidden { return nil }

`+padding)
	writeFile(t, filepath.Join(dir, "m", "go.mod"), "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n")
	writeFile(t, filepath.Join(dir, "m", "m.go"), `package m

import (
	"reflect"

	"example.com/dep"
)

func f(a dep.Plain, b dep.Of, c dep.Own, d dep.More, e dep.In, g dep.G[int]) {
	reflect.DeepEqual(a, a)
	reflect.DeepEqual(b, b)
	reflect.DeepEqual(c, c)
	reflect.DeepEqual(d, d)
	reflect.DeepEqual(e, e)
	reflect.DeepEqual(g, g)
	reflect.DeepEqual(dep.Hidden(), dep.Hidden())
}
`)
	g, err := load.Load(load.Options{Dir: filepath.Join(dir, "m"), Patterns: []string{"."}, CgoDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// Only what an earlier run left facts of is stored.
	analyzers := []*analysis.Analyzer{deepequalerrors.Analyzer, printf.Analyzer}
	lines := func(stored *StoredTypes) (out []int) {
		fset := token.NewFileSet()
		res := Run(g, Options{
			Fset: fset, Roots: g.Roots, Analyzers: analyzers, Sizes: types.SizesFor("gc", g.GoEnv["GOARCH"]), Prune: true, StoredTypes: stored,
		})
		for _, err := range res.Errors {
			t.Error(err)
		}
		for _, d := range res.Diagnostics {
			out = append(out, fset.Position(d.Pos).Line)
		}
		slices.Sort(out)
		return out
	}
	stored, gets := storeTypes(t, g, "example.com/dep", analyzers)
	source, again := lines(nil), lines(stored)
	if gets() == 0 {
		t.Fatal("the stored types were not read")
	}
	if want := []int{10, 11, 14, 15, 16}; !slices.Equal(source, want) || !slices.Equal(again, want) {
		t.Errorf("findings in lines %d from the source and %d from stored types, want %d", source, again, want)
	}
}
