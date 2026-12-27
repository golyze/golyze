package engine

import (
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/load"
)

// Other goroutines read the imports of a package while its frozen hash is computed.
func TestFrozenAPIKeepsImports(t *testing.T) {
	key := cache.NewHasher("test").Sum()
	a := &load.Package{ID: "a", Standard: true}
	b := &load.Package{ID: "b", Standard: true}
	p := &load.Package{ID: "p", Standard: true, Imports: []*load.Package{b, a}}
	state := map[*load.Package]*pkgState{}
	for _, q := range []*load.Package{a, b, p} {
		state[q] = &pkgState{key: key}
	}
	if _, ok := newFrozenAPIs(nil, state, "").key(p); !ok {
		t.Fatal("the package is not frozen")
	}
	if !slices.Equal(p.Imports, []*load.Package{b, a}) {
		t.Error("the imports of the package were reordered")
	}
}
