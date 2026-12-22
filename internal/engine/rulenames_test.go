package engine

import (
	"fmt"
	"go/ast"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golyze/internal/config"
	"github.com/wadackel/golyze/internal/driver"
	"github.com/wadackel/golyze/internal/linters"
)

type prints struct{ Yes bool }

func (*prints) AFact() {}

// printsRule reports calls of functions that call fmt.Println or, as that
// does, fmt.Fprintln, by a fact on each such function.
func printsRule(name string) *analysis.Analyzer {
	return &analysis.Analyzer{Name: name, Doc: name, FactTypes: []analysis.Fact{(*prints)(nil)}, Run: func(pass *analysis.Pass) (any, error) {
		for _, f := range pass.Files {
			for _, d := range f.Decls {
				fd, ok := d.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					id, ok := n.(*ast.Ident)
					if !ok {
						return true
					}
					fn, ok := pass.TypesInfo.Uses[id].(*types.Func)
					if !ok {
						return true
					}
					if name := fn.FullName(); name == "fmt.Println" || name == "fmt.Fprintln" {
						pass.ExportObjectFact(pass.TypesInfo.Defs[fd.Name], &prints{true})
					}
					if fn.Pkg() != pass.Pkg && pass.ImportObjectFact(fn, new(prints)) {
						pass.Reportf(id.Pos(), "%s prints", fn.Name())
					}
					return true
				})
			}
		}
		return nil, nil
	}}
}

// TestGoRuleNamedAsBuiltIn gives a Go rule with facts the names of golyze's
// own facts analyzers, which golyze treats in special ways, next to checks
// that use those analyzers.
func TestGoRuleNamedAsBuiltIn(t *testing.T) {
	var every []*analysis.Analyzer
	for _, l := range linters.All() {
		for _, c := range l.Checks {
			every = append(every, c.Analyzer)
		}
	}
	var names []string
	for _, a := range driver.FactAnalyzers(every) {
		if len(a.FactTypes) > 0 {
			if !driver.KnownFacts(a) {
				t.Errorf("%s: its facts are not in driver.depTiers: say how it runs on dependencies", a.Name)
			}
			names = append(names, a.Name)
		}
	}
	if len(names) < 10 {
		t.Fatalf("found only %q", names)
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"dep/go.mod": "module example.com/dep\n\ngo 1.27\n",
		"dep/d.go":   "package dep\n\nimport \"fmt\"\n\nfunc P() { fmt.Println() }\n",
		"m/go.mod":   "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/p/p.go":   "package p\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/dep\"\n)\n\nfunc F() { dep.P() }\n\nfunc G() { fmt.Println() }\n",
	})
	dir := filepath.Join(root, "m")
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	for _, name := range append(slices.Clone(names), "unique") {
		writeTree(t, dir, map[string]string{"golyze.yaml": fmt.Sprintf("extends: [golyze:recommended]\nrules:\n  local/%s: error\n", name)})
		cacheDir := t.TempDir()
		GoRules, IsWorker = []*analysis.Analyzer{printsRule(name)}, true
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		// The second run takes the dependency's facts from the cache.
		for _, src := range []string{"", "\n// edited\n"} {
			writeTree(t, dir, map[string]string{"p/p.go": "package p\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/dep\"\n)\n\nfunc F() { dep.P() }\n\nfunc G() { fmt.Println() }\n" + src})
			res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, is := range res.Issues {
				got = append(got, is.Rule+": "+is.Text)
			}
			slices.Sort(got)
			if want := "local/" + name + ": P prints\nlocal/" + name + ": Println prints"; strings.Join(got, "\n") != want {
				t.Errorf("edit %q: got %q, want %q", src, got, want)
			}
		}
	}
}
