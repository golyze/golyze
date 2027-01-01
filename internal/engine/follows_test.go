package engine

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/rulescan"
)

// reached lists the packages that pkg imports, directly or not.
func reached(pkg *types.Package) []*types.Package {
	var out []*types.Package
	seen := map[*types.Package]bool{pkg: true}
	var visit func(p *types.Package)
	visit = func(p *types.Package) {
		for _, d := range p.Imports() {
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
				visit(d)
			}
		}
	}
	visit(pkg)
	slices.SortFunc(out, func(a, b *types.Package) int { return strings.Compare(a.Path(), b.Path()) })
	return out
}

// sayRule reports on every package what say returns of it.
func sayRule(say func(*analysis.Pass) string) *analysis.Analyzer {
	return &analysis.Analyzer{Name: "facts", Doc: "facts", Run: func(pass *analysis.Pass) (any, error) {
		pass.Reportf(pass.Files[0].Name.Pos(), "%s: %s", pass.Pkg.Name(), say(pass))
		return nil, nil
	}}
}

// TestGoRuleFollows edits a package that others import, with a Go rule that
// looks further than what their source refers to. The cache has to follow the
// edit when the rule can see it, also through a package in between, and check
// no importer again when no rule can.
func TestGoRuleFollows(t *testing.T) {
	// A rule with facts runs on every package below a on each empty cache, and
	// unicode/utf8 imports no other.
	const a = "package a\n\nimport \"unicode/utf8\"\n\nfunc A() string { return string(utf8.AppendRune(nil, 'a')) }\n\ntype marker struct{}\n\ntype T struct{ F int }\n\nfunc (T) M() {}\n"
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/facts: error\n",
		"a/a.go":       a,
		"b/b.go":       "package b\n\nimport a \"example.com/m/a\"\n\nfunc B() string { return a.A() }\n\nvar V a.T\n",
		"c/c.go":       "package c\n\nimport \"example.com/m/b\"\n\nfunc C() string { return b.B() }\n",
		"d/d.go":       "package d\n\nimport \"example.com/m/b\"\n\nfunc D() { b.V.M() }\n",
	}
	names := sayRule(func(pass *analysis.Pass) string {
		var found []string
		for _, p := range reached(pass.Pkg) {
			for _, name := range []string{"Marker", "marker"} {
				if obj := p.Scope().Lookup(name); obj != nil && strings.HasPrefix(p.Path(), "example.com") {
					found = append(found, types.ObjectString(obj, nil))
				}
			}
		}
		return strings.Join(found, ", ")
	})
	lookedUp := rulescan.Follows{Names: []string{"Marker or marker"}, Imports: true}
	position := sayRule(func(pass *analysis.Pass) string {
		var found []string
		for _, obj := range pass.TypesInfo.Uses {
			if obj.Pkg() != nil && obj.Pkg() != pass.Pkg && strings.HasPrefix(obj.Pkg().Path(), "example.com") {
				found = append(found, fmt.Sprintf("%s at %d", obj.Name(), pass.Fset.Position(obj.Pos()).Line))
			}
		}
		slices.Sort(found)
		return strings.Join(slices.Compact(found), ", ")
	})
	// withFacts exports how many functions and methods a package has, and, when
	// asked, a fact about each function.
	withFacts := func(objects bool, say func(*analysis.Pass) string) *analysis.Analyzer {
		rule := sayRule(func(pass *analysis.Pass) string {
			n := 0
			for id, obj := range pass.TypesInfo.Defs {
				if fn, ok := obj.(*types.Func); ok && id.IsExported() {
					n++
					if objects && fn.Signature().Recv() == nil {
						pass.ExportObjectFact(fn, &lossyFact{N: 1})
					}
				}
			}
			pass.ExportPackageFact(&codedFact{fmt.Sprint("functions=", n)})
			return say(pass)
		})
		rule.FactTypes = []analysis.Fact{new(lossyFact), new(codedFact)}
		return rule
	}
	// far reads the fact of every package reached, which c does not refer to.
	far := withFacts(false, func(pass *analysis.Pass) string {
		var found []string
		for _, p := range reached(pass.Pkg) {
			var f codedFact
			if strings.HasPrefix(p.Path(), "example.com") && pass.ImportPackageFact(p, &f) {
				found = append(found, p.Name()+" "+f.note)
			}
		}
		return strings.Join(found, ", ")
	})
	// typed shows the types of the objects that have facts.
	typed := withFacts(true, func(pass *analysis.Pass) string {
		var found []string
		for _, of := range pass.AllObjectFacts() {
			if strings.HasPrefix(of.Object.Pkg().Path(), "example.com") {
				found = append(found, types.ObjectString(of.Object, (*types.Package).Name))
			}
		}
		slices.Sort(found)
		return strings.Join(found, ", ")
	})
	unused := a + "\nfunc Unused(x int) {}\n"
	// marked says which functions called have "marked" above their declaration.
	marked := sayRule(func(pass *analysis.Pass) string {
		var found []string
		for _, obj := range pass.TypesInfo.Uses {
			if fn, ok := obj.(*types.Func); ok && strings.HasPrefix(fn.Pkg().Path(), "example.com") {
				at := pass.Fset.Position(fn.Pos())
				data, _ := os.ReadFile(at.Filename)
				if strings.HasPrefix(strings.Split(string(data), "\n")[at.Line-2], "//marked") {
					found = append(found, fn.Name())
				}
			}
		}
		slices.Sort(found)
		return strings.Join(slices.Compact(found), ", ")
	})
	read := rulescan.Follows{Positions: true, Files: true}
	for _, tc := range []struct {
		name    string
		rule    *analysis.Analyzer
		follows rulescan.Follows
		file    string // a/a.go when empty
		edit    string
		// before replaces a/a.go when it is not empty.
		before string
		// computed is how many packages the edit has checked.
		computed int
		want     []string
	}{
		{name: "other name", rule: names, follows: lookedUp, edit: a + "\nfunc New() {}\n", computed: 1, want: []string{"b: type example.com/m/a.marker struct{}", "c: type example.com/m/a.marker struct{}"}},
		{name: "name added", rule: names, follows: lookedUp, edit: a + "\ntype Marker int\n", computed: 4, want: []string{"b: type example.com/m/a.Marker int, type example.com/m/a.marker struct{}", "c: type example.com/m/a.Marker int, type example.com/m/a.marker struct{}"}},
		{name: "name changed", rule: names, follows: lookedUp, edit: strings.Replace(a, "marker struct{}", "marker struct{ x int }", 1), computed: 4, want: []string{"c: type example.com/m/a.marker struct{x int}"}},
		{name: "name removed", rule: names, follows: lookedUp, edit: strings.Replace(a, "type marker struct{}\n", "", 1), computed: 4, want: []string{"c: "}},
		{
			name:    "imports",
			rule:    sayRule(func(pass *analysis.Pass) string { return fmt.Sprint(reached(pass.Pkg)) }),
			follows: rulescan.Follows{Imports: true}, computed: 5, // unicode/utf16 among them
			edit: strings.Replace(a, "\"unicode/utf8\"\n", "\"unicode/utf8\"\nimport _ \"unicode/utf16\"\n", 1), want: []string{`package utf16 ("unicode/utf16")`},
		},
		{name: "facts", rule: listRule(), follows: rulescan.Follows{Facts: true, Imports: true}, edit: a + "\nfunc New() {}\n", computed: 4, want: []string{"example.com/m/a:3 example.com/m/b:1 example.com/m/c:1"}},
		{name: "fact of a package reached", rule: far, follows: rulescan.Follows{Facts: true, Imports: true}, edit: a + "\nfunc (T) N() {}\n", computed: 4, want: []string{"c: a functions=3, b functions=1"}},
		{name: "object with a fact", rule: typed, follows: rulescan.Follows{Facts: true, Imports: true}, before: unused, edit: strings.Replace(unused, "x int", "x string", 1), computed: 4, want: []string{"b: func a.A() string, func a.Unused(x string)", "func a.Unused(x string), func b.B() string, func c.C() string"}},
		{name: "package name", rule: sayRule(func(pass *analysis.Pass) string { return fmt.Sprint(reached(pass.Pkg)) }), follows: rulescan.Follows{Imports: true}, before: strings.Replace(a, "package a", "package z", 1), edit: a, computed: 4, want: []string{"c: ", "package a (\"example.com/m/a\")"}},
		{name: "line shown", rule: position, follows: rulescan.Follows{Positions: true}, edit: strings.Replace(a, "func A", "// A is.\nfunc A", 1), computed: 3, want: []string{"b: A at 6, T at 10", "d: M at 12, V at 7"}},
		{name: "line shown, not moved", rule: position, follows: rulescan.Follows{Positions: true}, edit: a + "\n// The end.\n", computed: 1, want: []string{"b: A at 5, T at 9"}},
		{name: "line shown, taken by an identical one", rule: position, follows: rulescan.Follows{Positions: true}, edit: strings.Replace(a, "\ntype T", "/*\ntype T struct{ F int }\n*/\ntype T", 1), computed: 3, want: []string{"b: A at 5, T at 11"}},
		{name: "line not shown", rule: marked, follows: read, edit: strings.Replace(a, "type marker", "type other int\n\ntype marker", 1), computed: 1, want: []string{"b: "}},
		{name: "comment added", rule: marked, follows: read, edit: strings.Replace(a, "func A", "//marked\nfunc A", 1), computed: 2, want: []string{"b: A"}},
		{name: "comment of a method", rule: marked, follows: read, edit: strings.Replace(a, "func (T) M", "//marked\nfunc (T) M", 1), computed: 3, want: []string{"b: ", "d: M"}},
		{
			name: "file",
			rule: sayRule(func(pass *analysis.Pass) string {
				data, _ := os.ReadFile(filepath.Join(filepath.Dir(pass.Fset.Position(pass.Files[0].Pos()).Filename), "..", "go.mod"))
				return strings.ReplaceAll(string(data), "\n", " ")
			}),
			follows: rulescan.Follows{Files: true}, file: "go.mod", edit: files["go.mod"] + "\n// edited\n", computed: 4, want: []string{"c: module example.com/m  go 1.27  // edited"},
		},
	} {
		// Of a package that is only imported, the driver keeps less, and checks
		// what it imports of the standard library in the same run.
		for _, linted := range []struct {
			name     string
			patterns []string
		}{{"", []string{"./..."}}, {" imported", []string{"./b", "./c", "./d"}}} {
			t.Run(tc.name+linted.name, func(t *testing.T) {
				t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
				GoRules, GoRulesFollow, IsWorker = []*analysis.Analyzer{tc.rule}, tc.follows, true
				dir, cacheDir := t.TempDir(), t.TempDir()
				writeTree(t, dir, files)
				if tc.before != "" {
					writeTree(t, dir, map[string]string{"a/a.go": tc.before})
				}
				patterns := linted.patterns
				run := func(cacheDir string) ([]string, string) {
					t.Helper()
					cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
					if err != nil {
						t.Fatal(err)
					}
					var out strings.Builder
					res, err := Run(Options{Dir: dir, Patterns: patterns, Config: cfg, CacheDir: cacheDir, Log: &out})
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
				file := tc.file
				if file == "" {
					file = "a/a.go"
				}
				writeTree(t, dir, map[string]string{file: tc.edit})
				found, log := cachetest.Check(t, tc.name, cacheDir, run)
				for _, want := range tc.want {
					if !slices.ContainsFunc(found, func(s string) bool { return strings.Contains(s, want) }) {
						t.Errorf("no finding with %q in\n%s", want, strings.Join(found, "\n"))
					}
				}
				if n := computed(log); linted.name == "" && n != tc.computed {
					t.Errorf("the edit computed %d packages, want %d:\n%s", n, tc.computed, log)
				}
				// A run of one package alone finds its old entry, not those of
				// its importers, which hold what they saw after the edit.
				writeTree(t, dir, files)
				if tc.before != "" {
					writeTree(t, dir, map[string]string{"a/a.go": tc.before})
				}
				patterns = []string{"./a"}
				run(cacheDir)
				patterns = linted.patterns
				cachetest.Check(t, tc.name+", undone", cacheDir, run)
			})
		}
	}
}

// TestGoRuleStandardLibraryPlaces edits a package whose API has methods, fields
// and parameters that the standard library declares, with a Go rule that has
// facts and shows where the methods called are declared. The first run checks the
// standard library from its source, and the next ones take its shipped types,
// which name files that this machine does not have. No importer may be checked
// again for that, but one whose method is now another has to be.
func TestGoRuleStandardLibraryPlaces(t *testing.T) {
	const a = "package a\n\nimport (\n\t\"compress/flate\"\n\t\"context\"\n\t\"strings\"\n)\n\ntype T context.Context\n\ntype R strings.Reader\n\ntype S flate.Resetter\n\nvar Map = strings.Map\n"
	// zlib.Resetter has the only method of flate.Resetter.
	swapped := strings.ReplaceAll(strings.ReplaceAll(a, "compress/flate", "compress/zlib"), "flate.", "zlib.")
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/facts: error\n",
		"a/a.go":       a,
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\ntype T struct{ F a.T }\n\ntype R struct{ F a.R }\n\nvar Map = a.Map\n\nfunc F(s a.S) error { return s.Reset(nil, nil) }\n",
		"c/c.go":       "package c\n\nimport \"example.com/m/b\"\n\nvar V b.T\n\nvar R b.R\n\nvar Map = b.Map\n",
		// The edits then have no more of the standard library to check.
		"d/d.go": "package d\n\nimport _ \"compress/zlib\"\n",
	}
	rule := sayRule(func(pass *analysis.Pass) string {
		pass.ExportPackageFact(&codedFact{"seen"})
		var found []string
		for _, obj := range pass.TypesInfo.Uses {
			if fn, ok := obj.(*types.Func); ok && fn.Signature().Recv() != nil {
				found = append(found, fn.Name()+" in "+filepath.Base(pass.Fset.Position(fn.Pos()).Filename))
			}
		}
		slices.Sort(found)
		return strings.Join(found, ", ")
	})
	rule.FactTypes = []analysis.Fact{new(codedFact)}
	for _, tc := range []struct {
		name    string
		follows rulescan.Follows
	}{{"positions", rulescan.Follows{Positions: true}}, {"positions and files", rulescan.Follows{Positions: true, Files: true}}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { GoRules, GoRulesFollow, IsWorker = nil, rulescan.Follows{}, false })
			GoRules, GoRulesFollow, IsWorker = []*analysis.Analyzer{rule}, tc.follows, true
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, files)
			cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			run := func(cacheDir string) ([]string, string) {
				t.Helper()
				var log strings.Builder
				res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &log})
				if err != nil {
					t.Fatal(err)
				}
				var lines []string
				for _, is := range res.Issues {
					lines = append(lines, is.Text)
				}
				slices.Sort(lines)
				return lines, log.String()
			}
			if _, log := run(cacheDir); computed(log) <= 4 || !strings.Contains(log, "standard library types: true") {
				t.Fatalf("the first run did not check the standard library, or golyze ships no types for this toolchain:\n%s", log)
			}
			for _, step := range []struct {
				name, text string
				computed   int
				want       string
			}{
				{"first edit", a + "\n", 1, "b: Reset in inflate.go"},
				{"undone", a, 0, "b: Reset in inflate.go"},
				{"another type", swapped, 2, "b: Reset in reader.go"},
			} {
				writeTree(t, dir, map[string]string{"a/a.go": step.text})
				found, log := cachetest.Check(t, step.name, cacheDir, run)
				if !slices.Contains(found, step.want) {
					t.Errorf("%s: no finding %q in %q", step.name, step.want, found)
				}
				if n := computed(log); step.computed != n {
					t.Errorf("%s: computed %d packages, want %d:\n%s", step.name, n, step.computed, log)
				}
			}
		})
	}
}

// TestGoRuleHeldWaves edits a package at the bottom of a chain of imports with
// a Go rule that does not pass the scan. All importers have to be checked, and
// to find that out one import at a time would check each of them on its own.
func TestGoRuleHeldWaves(t *testing.T) {
	t.Cleanup(func() { GoRules, GoRulesHeld, IsWorker = nil, nil, false })
	GoRules, GoRulesHeld, IsWorker = []*analysis.Analyzer{sayRule(func(pass *analysis.Pass) string { return fmt.Sprint(len(reached(pass.Pkg))) })}, []string{"looks at everything"}, true
	const depth = 6
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/facts: error\n",
		"p0/p.go":      "package p0\n\nfunc F() {}\n",
		"other/o.go":   "package other\n",
	}
	for i := 1; i < depth; i++ {
		files[fmt.Sprintf("p%d/p.go", i)] = fmt.Sprintf("package p%d\n\nimport \"example.com/m/p%d\"\n\nfunc F() { p%d.F() }\n", i, i-1, i-1)
	}
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, files)
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	run := func() string {
		t.Helper()
		var out strings.Builder
		if _, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Log: &out}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	run()
	writeTree(t, dir, map[string]string{"p0/p.go": "package p0\n\nfunc F() {}\n\nfunc New() {}\n"})
	// p0 has no entry, and only its new API tells that p1 has to be checked.
	if log := run(); computed(log) != depth || !strings.Contains(log, "after 2 waves") {
		t.Errorf("the edit computed %d packages, want %d in 2 waves:\n%s", computed(log), depth, log)
	}
	writeTree(t, dir, map[string]string{"p0/p.go": "package p0\n\nfunc F() { println() }\n\nfunc New() {}\n"})
	if log := run(); computed(log) != 1 {
		t.Errorf("an edit of a body computed %d packages, want 1:\n%s", computed(log), log)
	}
}
