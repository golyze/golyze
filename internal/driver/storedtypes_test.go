package driver

import (
	"go/token"
	"go/types"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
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
