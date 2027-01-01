package engine

import (
	"encoding"
	"encoding/gob"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/printf"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
)

// lossyFact loses its note when encoded, codedFact keeps it, and nilFact
// keeps it but cannot be encoded while empty, as NilAway's InferredMap.
type (
	lossyFact struct {
		N    int
		note string
	}
	codedFact struct{ note string }
	nilFact   struct{ note *string }
	badFact   struct{ note string }
)

func (*lossyFact) AFact() {}
func (*codedFact) AFact() {}
func (*nilFact) AFact()   {}
func (*badFact) AFact()   {}

func (f *codedFact) GobEncode() ([]byte, error) { return []byte(f.note), nil }
func (f *codedFact) GobDecode(b []byte) error   { f.note = string(b); return nil }

func (f *nilFact) GobEncode() ([]byte, error) { return []byte(*f.note), nil }
func (f *nilFact) GobDecode(b []byte) error   { s := string(b); f.note = &s; return nil }

// factRule exports a fact with a note on each function, made by export, and
// reports the note read back at each use of another package's function.
func factRule[F any, P interface {
	*F
	analysis.Fact
}](export func(note string) P, note func(P) string) *analysis.Analyzer {
	return &analysis.Analyzer{Name: "facts", Doc: "facts", FactTypes: []analysis.Fact{P(new(F))}, Run: func(pass *analysis.Pass) (any, error) {
		for _, f := range pass.Files {
			for _, d := range f.Decls {
				if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil && pass.TypesInfo.Defs[fd.Name] != nil {
					pass.ExportObjectFact(pass.TypesInfo.Defs[fd.Name], export(fmt.Sprintf("%d statements", len(fd.Body.List))))
				}
			}
		}
		for id, obj := range pass.TypesInfo.Uses {
			if fn, ok := obj.(*types.Func); ok {
				if fact := P(new(F)); pass.ImportObjectFact(fn, fact) {
					pass.Reportf(id.Pos(), "%s has %q", fn.Name(), note(fact))
				}
			}
		}
		return nil, nil
	}}
}

// listRule reports how many facts AllObjectFacts lists for each package.
func listRule() *analysis.Analyzer {
	a := factRule(func(string) *lossyFact { return &lossyFact{N: 1} }, func(*lossyFact) string { return "" })
	export := a.Run
	a.Run = func(pass *analysis.Pass) (any, error) {
		quiet := *pass
		quiet.Report = func(analysis.Diagnostic) {}
		if _, err := export(&quiet); err != nil {
			return nil, err
		}
		counts := map[string]int{}
		for _, of := range pass.AllObjectFacts() {
			counts[of.Object.Pkg().Path()]++
		}
		pass.Reportf(pass.Files[0].Name.Pos(), "facts: %v", counts)
		return nil, nil
	}
	return a
}

// TestGoRuleFactsMatchUncached runs rules with facts on a package whose
// dependency is computed in the same run, comes from the cache, and is
// edited: importers must read what the encoded facts hold each time.
func TestGoRuleFactsMatchUncached(t *testing.T) {
	// The rules run on every package below a on each empty cache, and unicode/utf8
	// imports no other.
	const (
		a0 = "package a\n\nimport \"unicode/utf8\"\n\nfunc A() { own() }\n\nfunc own() {}\n\ntype hidden struct{}\n\nfunc (hidden) M() { _ = utf8.RuneLen }\n"
		a1 = "package a\n\nimport \"unicode/utf8\"\n\nfunc A() { own(); own() }\n\nfunc own() {}\n\ntype hidden struct{}\n\nfunc (hidden) M() { _ = utf8.RuneLen }\n"
		b0 = "package b\n\nimport \"example.com/m/a\"\n\nfunc B() { a.A() }\n"
		b1 = b0 + "\n// edited\n"
	)
	for _, tc := range []struct {
		name string
		rule *analysis.Analyzer
		held bool
		// want is b's findings before and after the edit of a; empty when
		// only the two runs are compared.
		want [2]string
	}{
		{"lossy", factRule(func(s string) *lossyFact { return &lossyFact{1, s} }, func(f *lossyFact) string { return f.note }), false, [2]string{`A has ""`, `A has ""`}},
		{"coded", factRule(func(s string) *codedFact { return &codedFact{s} }, func(f *codedFact) string { return f.note }), false, [2]string{`A has "1 statements"`, `A has "2 statements"`}},
		{"not encodable empty", factRule(func(s string) *nilFact { return &nilFact{&s} }, func(f *nilFact) string { return *f.note }), false, [2]string{`A has "1 statements"`, `A has "2 statements"`}},
		{"lists all", listRule(), true, [2]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { GoRules, GoRulesHeld, IsWorker = nil, nil, false })
			GoRules, IsWorker = []*analysis.Analyzer{tc.rule}, true
			if tc.held {
				GoRulesHeld = []string{"lists all facts"}
			}
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  local/facts: error\n"})
			for i, step := range []struct {
				a, b string
				want string
			}{{a0, b0, tc.want[0]}, {a0, b1, tc.want[0]}, {a1, b1, tc.want[1]}} {
				writeTree(t, dir, map[string]string{"a/a.go": step.a, "b/b.go": step.b})
				want, _ := cachetest.Check(t, fmt.Sprintf("step %d", i), cacheDir, func(cacheDir string) ([]string, string) {
					found, _ := factFindings(t, dir, cacheDir)
					return strings.Split(found, "\n"), ""
				})
				if !slices.ContainsFunc(want, func(s string) bool { return strings.HasPrefix(s, "b.go: "+step.want) }) {
					t.Errorf("step %d: got %q, want b.go: %s", i, want, step.want)
				}
			}
		})
	}
}

// factFindings runs the rules on dir and lists the findings and the errors.
func factFindings(t *testing.T, dir, cacheDir string) (string, []error) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, is := range res.Issues {
		lines = append(lines, filepath.Base(is.Pos.Filename)+": "+is.Text)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n"), res.Errors
}

// TestGoRuleFactNotEncodable checks that a fact gob rejects is one error
// that names the analyzer, however many packages export it.
func TestGoRuleFactNotEncodable(t *testing.T) {
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	GoRules, IsWorker = []*analysis.Analyzer{factRule(func(s string) *badFact { return &badFact{s} }, func(f *badFact) string { return f.note })}, true
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  local/facts: error\n",
		"a/a.go": "package a\n\nfunc A() {}\n", "b/b.go": "package b\n\nimport \"example.com/m/a\"\n\nfunc B() { a.A() }\n",
	})
	_, errs := factFindings(t, dir, t.TempDir())
	if err := errors.Join(errs...); len(errs) != 1 || !strings.Contains(err.Error(), "facts: encoding a fact of type *engine.badFact") {
		t.Errorf("got %d errors, want one that names the analyzer and the fact:\n%v", len(errs), err)
	}
}

// TestGoRuleFactNameTaken enables x/tools' printf as a Go rule next to
// golyze's copy: gob gives both fact types the name *printf.isWrapper.
func TestGoRuleFactNameTaken(t *testing.T) {
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	GoRules, IsWorker = []*analysis.Analyzer{printf.Analyzer}, true
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  local/printf: error\n  govet/printf: error\n",
		"a/a.go": "package a\n\nimport \"fmt\"\n\nfunc Logf(f string, args ...any) { fmt.Printf(f, args...) }\n",
		"b/b.go": "package b\n\nimport \"example.com/m/a\"\n\nfunc B() { a.Logf(\"%d\", \"x\") }\n",
	})
	if got, errs := factFindings(t, dir, t.TempDir()); len(errs) > 0 || !strings.Contains(got, "b.go: ") {
		t.Errorf("got %q, errors %v; want the finding on b's call", got, errs)
	}
}

// TestKnownFactsEncodeWhole checks that encoding loses nothing of the facts
// golyze hands to importers as they are (driver.KnownFacts): every field is
// exported or its type encodes itself.
func TestKnownFactsEncodeWhole(t *testing.T) {
	// inline reads rhsObj only in the package that declares the constant.
	own := map[string]bool{
		"inline *inline.goFixInlineConstFact.rhsObj": true,
		// Set only in the fact that nilness hands over to be filled in, never in one that it exports.
		"nilness *nilness.nilnessFact.one":   true,
		"nilness *nilness.nilnessFact.rough": true,
	}
	encoders := []reflect.Type{reflect.TypeFor[gob.GobEncoder](), reflect.TypeFor[encoding.BinaryMarshaler]()}
	var check func(at string, typ reflect.Type, seen map[reflect.Type]bool)
	check = func(at string, typ reflect.Type, seen map[reflect.Type]bool) {
		if seen[typ] {
			return
		}
		seen[typ] = true
		for _, e := range encoders {
			if typ.Implements(e) || reflect.PointerTo(typ).Implements(e) {
				return
			}
		}
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			check(at, typ.Elem(), seen)
		case reflect.Map:
			check(at+" key", typ.Key(), seen)
			check(at, typ.Elem(), seen)
		case reflect.Struct:
			for f := range typ.Fields() {
				if own[at+"."+f.Name] {
					continue
				}
				if !f.IsExported() {
					t.Errorf("%s.%s is not exported: importers would read it only when the package is not from the cache", at, f.Name)
					continue
				}
				check(at+"."+f.Name, f.Type, seen)
			}
		case reflect.Interface, reflect.Func, reflect.Chan, reflect.UnsafePointer:
			t.Errorf("%s is a %s: check what gob makes of it", at, typ)
		}
	}
	var every []*analysis.Analyzer
	for _, l := range builtIn() {
		for _, c := range l.Checks {
			every = append(every, c.Analyzer)
		}
	}
	checked := 0
	for _, a := range driver.FactAnalyzers(every) {
		if !driver.KnownFacts(a) {
			continue // encoded and decoded in every run
		}
		for _, f := range a.FactTypes {
			check(a.Name+" "+reflect.TypeOf(f).String(), reflect.TypeOf(f), map[reflect.Type]bool{})
			checked++
		}
	}
	if checked < 10 {
		t.Errorf("checked only %d fact types", checked)
	}
}

// TestInlineFactDigestAcrossProcesses edits a comment in a package with an
// inline fact, whose GobEncode uses gob itself, in a process of its own: the
// importer must not be checked again. Packages that finish before it have
// their entries written while its fact is encoded.
func TestInlineFactDigestAcrossProcesses(t *testing.T) {
	const env = "GOLYZE_TEST_INLINE_DIR"
	if dir := os.Getenv(env); dir != "" {
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: filepath.Join(dir, "cache"), Log: os.Stderr}); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/inline: error\n",
		"c0/c.go":      "package c0\n\nconst C = 1\n",
		"p/p.go":       "package p\n\nimport \"example.com/m/a\"\n\nfunc F() int { return a.New(1) }\n",
	}
	const depth = 8
	for i := 1; i <= depth; i++ {
		files[fmt.Sprintf("c%d/c.go", i)] = fmt.Sprintf("package c%d\n\nimport \"example.com/m/c%d\"\n\nconst C = c%d.C + 1\n", i, i-1, i-1)
	}
	a := fmt.Sprintf("package a\n\nimport \"example.com/m/c%d\"\n\n//go:fix inline\nfunc Old(x int) int { return New(x) }\n\nfunc New(x int) int { return x + c%d.C }\n", depth, depth)
	files["a/a.go"] = a
	writeTree(t, dir, files)
	run := func() string {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), env+"="+dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return string(out)
	}
	run()
	writeTree(t, dir, map[string]string{"a/a.go": a + "\n// edited\n"})
	if log := run(); computed(log) != 1 {
		t.Errorf("a comment edit computed %d packages, want 1:\n%s", computed(log), log)
	}
}
