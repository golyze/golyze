package driver

import (
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wadackel/golyze/internal/check"
	"github.com/wadackel/golyze/internal/load"
)

// TestKeptImports checks which imports a dependency checked at ModeAPI is
// checked against: those its declarations refer to, dot imports, and
// those of a body kept for the new-like test, but not those referred to
// only in function bodies or imported for side effects.
func TestKeptImports(t *testing.T) {
	src := `package p

import (
	. "dot"
	_ "blank"
	"body"
	"sig"
	r "renamed"
	"initial"
	"literal"
	"newlike"
)

type T struct{ F sig.Type }

var V = initial.F()

var W = func() { literal.G() }

func F(x r.Type) { body.H() }

func N(x int) *newlike.T { return &newlike.T{} }
`
	dir := t.TempDir()
	name := filepath.Join(dir, "p.go")
	if err := os.WriteFile(name, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &load.Graph{ByID: map[string]*load.Package{}}
	p := &load.Package{ID: "p", PkgPath: "p", Name: "p", GoFiles: []string{name}, ImportMap: map[string]string{}}
	for _, path := range []string{"dot", "blank", "body", "sig", "renamed", "initial", "literal", "newlike"} {
		d := &load.Package{ID: path, PkgPath: path, Name: path}
		g.ByID[path] = d
		p.Imports = append(p.Imports, d)
		p.ImportMap[path] = path
	}
	u := &check.Unit{Pkg: p, Mode: check.ModeAPI}
	check.Parse(check.Options{Fset: token.NewFileSet()}, u)
	var got []string
	for _, d := range keptImports(g, u) {
		got = append(got, d.ID)
	}
	slices.Sort(got)
	want := []string{"dot", "initial", "literal", "newlike", "renamed", "sig"}
	if !slices.Equal(got, want) {
		t.Errorf("kept %v, want %v", got, want)
	}
}
