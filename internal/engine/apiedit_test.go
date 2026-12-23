package engine

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// apiEditBase is a module whose importers depend on a dependency's API in
// the ways an edit to that API can change their type check: by selecting
// through a field whose type another package declares, by a dot import, by
// embedding, by asserting an interface, by comparing values of a type a
// function returns, by a constant's value, and by inferring a type
// argument. One importer also uses package unsafe, which go list gives no
// package to place its objects in.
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
	"compare/compare.go": "package compare\n\nimport \"example.com/m/d\"\n\nvar Same = d.New() == d.New()\n",
	"unrelated/unrel.go": "package unrelated\n\nimport \"example.com/m/d\"\n\nvar _ d.S\n",
	"unsafe/unsafe.go":   "package unsafe\n\nimport (\n\tgounsafe \"unsafe\"\n\n\t\"example.com/m/d\"\n)\n\nvar Size = gounsafe.Sizeof(d.S{})\n",
	"copy/copy.go":       "package copy\n\nimport \"example.com/m/d\"\n\nfunc Take(t d.T) d.T { return t }\n",
}

// TestAPIEditsMatchUncached edits the dependency's API in each way an
// importer's type check can see and checks that a run through the cache
// gives the issues of a run without one, after the edit and after it is
// undone. Each edit starts from the base.
func TestAPIEditsMatchUncached(t *testing.T) {
	d := apiEditBase["d/d.go"]
	// computed, when set, is how many packages the run through the cache
	// computes: an exported name added computes the edited package and its
	// dot importer, whose names it can collide with, but no other importer.
	// Undone, the edited package's entry from the base holds without its
	// types, and its importers hold by the hashes they kept from the base.
	for _, tc := range []struct {
		name             string
		files            map[string]string
		computed, undone int
	}{
		{"exported function added", map[string]string{"d/d.go": d + "\nfunc Added() {}\n"}, 2, 1},
		{"exported type added", map[string]string{"d/d.go": d + "\ntype Added struct{ A int }\n"}, 2, 1},
		{"unrelated method added", map[string]string{"d/d.go": d + "\ntype U struct{}\n\nfunc (U) M() {}\n"}, 2, 1},
		{"name a dot importer declares", map[string]string{"d/d.go": d + "\nfunc Extra() int { return 2 }\n"}, 0, 0},
		{"field of another package's type renamed", map[string]string{"e/e.go": "package e\n\ntype X struct{ Z int }\n"}, 0, 0},
		{"lock added to an unexported field of another package's type", map[string]string{"e/e.go": "package e\n\nimport \"sync\"\n\ntype X struct {\n\tY  int\n\tmu sync.Mutex\n}\n"}, 0, 0},
		{"method that makes a promoted one ambiguous", map[string]string{"d/d.go": d + "\nfunc (S) Z() int { return 2 }\n"}, 0, 0},
		{"method an interface needs removed", map[string]string{"d/d.go": strings.Replace(d, "func (S) M() {}\n", "", 1)}, 0, 0},
		{"type a function returns made incomparable", map[string]string{"d/d.go": strings.Replace(d, "type T struct{ F e.X }", "type T struct {\n\tF e.X\n\tS []int\n}", 1)}, 0, 0},
		{"constant changed", map[string]string{"d/d.go": strings.Replace(d, "const N = 3", "const N = 4", 1)}, 0, 0},
		{"type parameter constrained", map[string]string{"d/d.go": strings.Replace(d, "Map[V any]", "Map[V ~string]", 1)}, 0, 0},
		{"function's result changed", map[string]string{"d/d.go": strings.Replace(d, "func New() T { return T{} }", "func New() *T { return &T{} }", 1)}, 0, 0},
		{"unexported function added", map[string]string{"d/d.go": d + "\nfunc added() {}\n"}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			writeTree(t, dir, apiEditBase)
			if base, _ := lintTree(t, dir, ""); slices.ContainsFunc(base, func(s string) bool { return strings.Contains(s, "golyze/typecheck") }) {
				t.Fatalf("the base does not type-check: %q", base)
			}
			lintTree(t, dir, cache)
			base := map[string]string{}
			for name := range tc.files {
				base[name] = apiEditBase[name]
			}
			for _, step := range []struct {
				name     string
				files    map[string]string
				computed int
			}{{"edited", tc.files, tc.computed}, {"undone", base, tc.undone}} {
				writeTree(t, dir, step.files)
				got, log := lintTree(t, dir, cache)
				want, _ := lintTree(t, dir, "")
				if !slices.Equal(got, want) {
					t.Errorf("%s, through the cache:\n%s\nwithout:\n%s\nlog:\n%s", step.name, strings.Join(got, "\n"), strings.Join(want, "\n"), log)
				}
				if n := computed(log); step.computed != 0 && n != step.computed {
					t.Errorf("%s: computed %d packages, want %d\n%s", step.name, n, step.computed, log)
				}
			}
		})
	}
}

// computed sums the packages a run's log says its waves computed.
func computed(log string) int {
	n := 0
	for line := range strings.SplitSeq(log, "\n") {
		var wave, c int
		if _, err := fmt.Sscanf(line[max(strings.Index(line, "wave"), 0):], "wave %d: computed %d packages", &wave, &c); err == nil {
			n += c
		}
	}
	return n
}

// TestObjectHashOrder checks that an object's hash does not depend on
// which objects were hashed before it, with types that refer to each
// other in a cycle and to a type outside the cycle.
func TestObjectHashOrder(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", `package p

type A struct{ B *B; C C }
type B struct{ A *A }
type C struct{ D D }
type D int
func F() A { return A{} }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("example.com/p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	notStd := func(*types.Package) bool { return false }
	names := []string{"F", "A", "B", "C", "D"}
	want := map[string]any{}
	oh := newObjectHasher(notStd)
	for _, n := range names {
		want[n] = oh.hash(pkg.Scope().Lookup(n))
		if reflect.ValueOf(want[n]).IsZero() {
			t.Fatalf("%s hashed to zero", n)
		}
	}
	slices.Reverse(names)
	oh = newObjectHasher(notStd)
	for _, n := range names {
		if got := any(oh.hash(pkg.Scope().Lookup(n))); got != want[n] {
			t.Errorf("%s: hash depends on order", n)
		}
	}
}

// TestAPIEditSequences runs edits one after another through one cache and
// compares each run with one without a cache. Each sequence starts from
// the base.
func TestAPIEditSequences(t *testing.T) {
	d := apiEditBase["d/d.go"]
	for _, tc := range []struct {
		name  string
		steps []map[string]string
	}{
		// The importer's entry records what it resolved; the name it
		// failed to resolve is nowhere in it.
		{"a name used before the dependency declares it", []map[string]string{
			{"later/later.go": "package later\n\nimport \"example.com/m/d\"\n\nfunc F() { d.Later() }\n"},
			{"d/d.go": d + "\nfunc Later() {}\n"},
		}},
		{"the dependency's package name changed", []map[string]string{
			{"d/d.go": strings.Replace(d, "package d", "package dd", 1)},
		}},
		// The rule looks d.I up by name: the importer refers to d.S only.
		{"a rule finds the dependency's interface by name", []map[string]string{
			{
				"golyze.yaml":             "extends: [golyze:recommended]\nrules:\n  local/impl:\n    level: error\n",
				".golyze/rules/impl.yaml": "message: \"{x} implements I.\"\nhint: Pass something else.\npattern: use($x)\nwhere:\n  x: { implements: example.com/m/d.I }\n",
				"rule/rule.go":            "package rule\n\nimport \"example.com/m/d\"\n\nfunc use(any) {}\n\nfunc F() { use(d.S{}) }\n",
			},
			{"d/d.go": strings.Replace(d, "type I interface{ M() }", "type I interface {\n\tM()\n\tQ()\n}", 1)},
		}},
		{"a blank-imported dependency stops parsing", []map[string]string{
			{"blank/blank.go": "package blank\n\nimport _ \"example.com/m/d\"\n\nfunc F(s []int) { s = append(s, 1) }\n"},
			{"d/d.go": d + "\nfunc Broken(\n"},
		}},
		// An importer of a package that does not parse runs no analyzer
		// that needs its dependencies sound.
		{"the dependency stops parsing", []map[string]string{
			{"d/d.go": d + "\nfunc Broken(\n"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			writeTree(t, dir, apiEditBase)
			lintTree(t, dir, cache)
			for i, step := range tc.steps {
				writeTree(t, dir, step)
				got, log := lintTree(t, dir, cache)
				want, _ := lintTree(t, dir, "")
				if !slices.Equal(got, want) {
					t.Errorf("step %d, through the cache:\n%s\nwithout:\n%s\nlog:\n%s", i, strings.Join(got, "\n"), strings.Join(want, "\n"), log)
				}
			}
		})
	}
}
