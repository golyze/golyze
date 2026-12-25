package load

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestExtend(t *testing.T) {
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"a/a.go": "package a\n\nimport \"example.com/m/c\"\n\nvar _ c.T\n",
		"b/b.go": "package b\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/m/a\"\n\t\"example.com/m/c\"\n)\n\nvar _ = fmt.Sprint(a.X, c.T{})\n",
		"c/c.go": "package c\n\ntype T struct{}\n",
	} {
		writeTestFile(t, filepath.Join(dir, name), text)
	}
	o := Options{Dir: dir, Patterns: []string{"./a"}}
	g, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Extend(o, []string{"example.com/m/b", "example.com/m/none"}); err != nil {
		t.Fatal(err)
	}
	b := g.ByID["example.com/m/b"]
	if b == nil {
		t.Fatal("no package b")
	}
	for _, path := range []string{"example.com/m/a", "example.com/m/c", "fmt"} {
		if p := g.ByID[path]; p == nil || !slices.Contains(b.Imports, p) {
			t.Errorf("b does not import the %s of the graph", path)
		}
	}
	if none := g.ByID["example.com/m/none"]; none == nil || len(none.Errors) == 0 {
		t.Errorf("no error for a package that does not exist: %+v", none)
	}
	seen := map[string]bool{}
	for _, p := range g.Packages {
		if seen[p.ID] {
			t.Errorf("%s is there twice", p.ID)
		}
		seen[p.ID] = true
		if p.Target != (p.PkgPath == "example.com/m/a") {
			t.Errorf("%s: target %v", p.ID, p.Target)
		}
	}
	if len(g.Roots) != 1 || g.Roots[0].PkgPath != "example.com/m/a" {
		t.Errorf("roots: %v", g.Roots)
	}
	if g.Toolchain == "" {
		t.Error("no toolchain, although the graph has fmt")
	}
}
