package engine

import (
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/rulescan"
)

// marksFact has each function of a package, by name, and whether it calls Mark, also
// through others.
type marksFact map[string]bool

func (*marksFact) AFact() {}

// marksRule reports each call of a function in another package that calls Mark.
func marksRule() *analysis.Analyzer {
	a := &analysis.Analyzer{Name: "facts", Doc: "facts", FactTypes: []analysis.Fact{new(marksFact)}}
	a.Run = func(pass *analysis.Pass) (any, error) {
		here, bodies := marksFact{}, map[*types.Func]*ast.BlockStmt{}
		for _, f := range pass.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok {
					bodies[pass.TypesInfo.Defs[fd.Name].(*types.Func)] = fd.Body
				}
			}
		}
		var marks func(fn *types.Func) bool
		marks = func(fn *types.Func) bool {
			fn = fn.Origin()
			name := fn.FullName()
			if fn.Pkg() != pass.Pkg {
				var fact marksFact
				return fn.Pkg() != nil && pass.ImportPackageFact(fn.Pkg(), &fact) && fact[name]
			}
			if _, done := here[name]; !done {
				here[name] = fn.Name() == "Mark"
				ast.Inspect(bodies[fn], func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok {
						if to, ok := pass.TypesInfo.Uses[id].(*types.Func); ok && marks(to) {
							here[name] = true
							if to.Pkg() != pass.Pkg {
								pass.Reportf(id.Pos(), "%s: %s marks", fn.Name(), to.Name())
							}
						}
					}
					return true
				})
			}
			return here[name]
		}
		for fn := range bodies {
			marks(fn)
		}
		pass.ExportPackageFact(&here)
		return nil, nil
	}
	return a
}

// TestEntryPerFunction edits a package that others import, with a rule that has a fact with
// an entry for each function. Only the packages that refer to a function whose entry
// changed are checked again.
func TestEntryPerFunction(t *testing.T) {
	t.Cleanup(driver.AddEntryPerFunction(new(marksFact)))
	const a = `package a

func Mark() {}

func A() { helper() }

func helper() {}

func other() {}

type T struct{}

func (T) M() {}

type hidden struct{}

func (*hidden) M() {}

func Get() *hidden { return nil }

func Gen[E any](e E) {}

type Box[E any] struct{}

func (Box[E]) M() {}
`
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/facts: error\n",
		"a/a.go":       a,
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc B() { a.A() }\n",
		"c/c.go":       "package c\n\nimport \"example.com/m/b\"\n\nfunc C() { b.B() }\n",
		"d/d.go":       "package d\n\nimport \"example.com/m/a\"\n\nvar V struct{ a.T }\n",
		"e/e.go":       "package e\n\nimport \"example.com/m/d\"\n\nfunc E() { d.V.M() }\n",
		"f/f.go":       "package f\n\nimport \"example.com/m/a\"\n\nfunc F() { a.Get().M() }\n",
		"g/g.go":       "package g\n\nimport \"example.com/m/a\"\n\nfunc G() { a.Gen(1) }\n",
		"h/h.go":       "package h\n\nimport \"example.com/m/a\"\n\nfunc H() { a.Box[int]{}.M() }\n",
	}
	for _, tc := range []struct {
		name, old, new string
		computed       int
		want           []string
	}{
		{"function added", "func A(", "func Added() { Mark() }\n\nfunc A(", 1, nil},
		{"function that nothing calls", "func other() {", "func other() { Mark()", 1, nil},
		{"function", "func A() {", "func A() { Mark();", 3, []string{"B: A marks", "C: B marks"}},
		{"through an unexported function", "func helper() {", "func helper() { Mark()", 3, []string{"B: A marks", "C: B marks"}},
		{"promoted method", "func (T) M() {", "func (T) M() { Mark()", 3, []string{"E: M marks"}},
		{"method of an unexported type", "func (*hidden) M() {", "func (*hidden) M() { Mark()", 2, []string{"F: M marks"}},
		{"generic function", "func Gen[E any](e E) {", "func Gen[E any](e E) { Mark()", 2, []string{"G: Gen marks"}},
		{"method of a generic type", "func (Box[E]) M() {", "func (Box[E]) M() { Mark()", 2, []string{"H: M marks"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
			GoRules, IsWorker = []*analysis.Analyzer{marksRule()}, true
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, files)
			run := func(cacheDir string) ([]string, string) {
				t.Helper()
				cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
				if err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &out})
				if err != nil {
					t.Fatal(err)
				}
				var lines []string
				for _, is := range res.Issues {
					lines = append(lines, is.Text)
				}
				slices.Sort(lines)
				return lines, out.String()
			}
			run(cacheDir)
			edited := strings.Replace(a, tc.old, tc.new, 1)
			if edited == a {
				t.Fatal("no edit")
			}
			writeTree(t, dir, map[string]string{"a/a.go": edited})
			found, log := cachetest.Check(t, tc.name, cacheDir, run)
			if !slices.Equal(found, tc.want) {
				t.Errorf("got %q, want %q", found, tc.want)
			}
			if n := computed(log); n != tc.computed {
				t.Errorf("the edit computed %d packages, want %d:\n%s", n, tc.computed, log)
			}
			writeTree(t, dir, files)
			if found, _ := cachetest.Check(t, tc.name+", undone", cacheDir, run); len(found) > 0 {
				t.Errorf("undone: %q", found)
			}
		})
	}
}
