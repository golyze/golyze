package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

// TestReusableRoots has the tests of two packages import each other, so only
// one of the two can give its facts to the other's dependency.
func TestReusableRoots(t *testing.T) {
	dir := t.TempDir()
	pkg := func(id, path, forTest string, size int, imports ...*load.Package) *load.Package {
		file := filepath.Join(dir, strings.NewReplacer("/", "_", " ", "_").Replace(id)+".go")
		if err := os.WriteFile(file, make([]byte, size), 0o644); err != nil {
			t.Fatal(err)
		}
		return &load.Package{ID: id, PkgPath: path, ForTest: forTest, GoFiles: []string{file}, Sources: []string{file}, Imports: imports, Module: &load.Module{Main: true}}
	}
	// The tests of m/w import another module, which imports m/x, whose tests
	// import m/w.
	w, x := pkg("m/w", "m/w", "", 1), pkg("m/x", "m/x", "", 1)
	kit := pkg("kit", "kit", "", 1, x)
	kit.Module = &load.Module{}
	wTest := pkg("m/w [m/w.test]", "m/w", "m/w", 10, kit)
	xTest := pkg("m/x [m/x.test]", "m/x", "m/x", 1, w)
	r := newReusable([]*load.Package{wTest, xTest}, nil, &load.Sources{})
	if r.of(w) != wTest || r.of(x) != nil {
		t.Errorf("through another module: m/w gets its facts from %v and m/x from %v", r.of(w), r.of(x))
	}
	for _, large := range []string{"m/a", "m/b"} {
		size := map[string]int{"m/a": 10, "m/b": 10, large: 1000}
		a, b, c := pkg("m/a", "m/a", "", 1), pkg("m/b", "m/b", "", 1), pkg("m/c", "m/c", "", 1)
		aTest := pkg("m/a [m/a.test]", "m/a", "m/a", size["m/a"], b, c)
		bTest := pkg("m/b [m/b.test]", "m/b", "m/b", size["m/b"], a, c)
		cTest := pkg("m/c [m/c.test]", "m/c", "m/c", 1)
		r := newReusable([]*load.Package{aTest, bTest, cTest}, nil, &load.Sources{})
		if got := r.of(c); got != cTest {
			t.Errorf("m/c gets its facts from %v, want its root", got)
		}
		for path, p := range map[string]*load.Package{"m/a": a, "m/b": b} {
			if got := r.of(p) != nil; got != (path == large) {
				t.Errorf("with %s the larger, a root gives the facts of %s: %v", large, path, got)
			}
		}
	}
}
