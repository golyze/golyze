package engine

import (
	"slices"
	"strings"
	"testing"
)

// apiEditBase is a module whose importers depend on a dependency's API in
// the ways an edit to that API can change their type check: by selecting
// through a field whose type another package declares, by a dot import, by
// embedding, by asserting an interface, by a constant's value, and by
// inferring a type argument.
var apiEditBase = map[string]string{
	"go.mod":      "module example.com/m\n\ngo 1.27\n",
	"golyze.yaml": "extends: [golyze:recommended]\n",
	"e/e.go":      "package e\n\ntype X struct{ Y int }\n",
	"d/d.go": `package d

import "example.com/m/e"

type T struct{ F e.X }

type S struct{}

func (S) M() {}

type I interface{ M() }

const N = 3

func Map[V any](v V) V { return v }

func New() T { return T{} }
`,
	"field/field.go":     "package field\n\nimport \"example.com/m/d\"\n\nfunc Y() int { return d.New().F.Y }\n",
	"dot/dot.go":         "package dot\n\nimport . \"example.com/m/d\"\n\nfunc Extra() int { return 1 }\n\nvar _ = New\n",
	"embed/embed.go":     "package embed\n\nimport \"example.com/m/d\"\n\ntype Inner struct{}\n\nfunc (Inner) Z() int { return 1 }\n\ntype K struct {\n\td.S\n\tInner\n}\n\nfunc Use() int { return K{}.Z() }\n",
	"iface/iface.go":     "package iface\n\nimport \"example.com/m/d\"\n\nvar _ d.I = d.S{}\n",
	"constant/c.go":      "package constant\n\nimport \"example.com/m/d\"\n\nvar A [4]int\n\nvar _ = A[d.N]\n",
	"infer/infer.go":     "package infer\n\nimport \"example.com/m/d\"\n\nvar V int = d.Map(1)\n",
	"unrelated/unrel.go": "package unrelated\n\nimport \"example.com/m/d\"\n\nvar _ d.S\n",
}

// TestAPIEditsMatchUncached edits the dependency's API in each way an
// importer's type check can see and checks that a run through the cache
// gives the issues of a run without one. Each edit starts from the base.
func TestAPIEditsMatchUncached(t *testing.T) {
	d := apiEditBase["d/d.go"]
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"exported function added", map[string]string{"d/d.go": d + "\nfunc Added() {}\n"}},
		{"name a dot importer declares", map[string]string{"d/d.go": d + "\nfunc Extra() int { return 2 }\n"}},
		{"field of another package's type renamed", map[string]string{"e/e.go": "package e\n\ntype X struct{ Z int }\n"}},
		{"method that makes a promoted one ambiguous", map[string]string{"d/d.go": d + "\nfunc (S) Z() int { return 2 }\n"}},
		{"method an interface needs removed", map[string]string{"d/d.go": strings.Replace(d, "func (S) M() {}\n", "", 1)}},
		{"constant changed", map[string]string{"d/d.go": strings.Replace(d, "const N = 3", "const N = 4", 1)}},
		{"type parameter constrained", map[string]string{"d/d.go": strings.Replace(d, "Map[V any]", "Map[V ~string]", 1)}},
		{"function's result changed", map[string]string{"d/d.go": strings.Replace(d, "func New() T { return T{} }", "func New() *T { return &T{} }", 1)}},
		{"unexported function added", map[string]string{"d/d.go": d + "\nfunc added() {}\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			writeTree(t, dir, apiEditBase)
			if base, _ := lintTree(t, dir, ""); slices.ContainsFunc(base, func(s string) bool { return strings.Contains(s, "golyze/typecheck") }) {
				t.Fatalf("the base does not type-check: %q", base)
			}
			lintTree(t, dir, cache)
			writeTree(t, dir, tc.files)
			got, log := lintTree(t, dir, cache)
			want, _ := lintTree(t, dir, "")
			if !slices.Equal(got, want) {
				t.Errorf("through the cache:\n%s\nwithout:\n%s\nlog:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), log)
			}
		})
	}
}
