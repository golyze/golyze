package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/upstream/findings"
)

// register adds a linter of the test's own, so that the tests depend on none of
// golyze's. Its rule reports every ==.
func register(t *testing.T) {
	a := &analysis.Analyzer{Name: "eqtest", Doc: "Reports ==.", Run: func(pass *analysis.Pass) (any, error) {
		for _, f := range pass.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if b, ok := n.(*ast.BinaryExpr); ok && b.Op == token.EQL {
					pass.Reportf(b.Pos(), "equality")
				}
				return true
			})
		}
		return nil, nil
	}}
	linters.Replace(a.Name, &linters.Linter{Name: a.Name, Checks: []*linters.Check{{Name: "equality", Analyzer: a}}})
	t.Cleanup(func() { linters.Replace(a.Name) })
}

func TestLint(t *testing.T) {
	register(t)
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := writeFile(filepath.Join(dir, name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	// Two findings on one line, and a rule file that turns their rules off.
	write("m.go", "package m\n\nfunc F(a bool) bool { return a == true && a == true }\n")
	write(".golyze.yaml", "rules:\n  eqtest/equality: off\n")
	write("broken/b.go", "package broken\n\nvar x int = \"\"\n")
	t.Chdir(dir)

	var out bytes.Buffer
	if err := lint([]string{"eqtest"}, []string{"./..."}, &out); err != nil {
		t.Fatal(err)
	}
	var got findings.Output
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := lint([]string{"eqtest/equality"}, []string{"."}, &out); err != nil {
		t.Fatal(err)
	}
	var one findings.Output
	if err := json.Unmarshal(out.Bytes(), &one); err != nil {
		t.Fatal(err)
	}
	if len(one.Rules) != 1 || len(one.Findings) != 2 {
		t.Errorf("got %+v for one rule, want its 2 findings", one)
	}
	n := 0
	for _, f := range got.Findings {
		if f.Rule == "eqtest/equality" && f.File == "m.go" && f.Line == 3 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("got %d findings of eqtest/equality, want 2: %+v", n, got.Findings)
	}
	if want := []string{"broken/b.go"}; !reflect.DeepEqual(got.Untyped, want) {
		t.Errorf("untyped %v, want %v", got.Untyped, want)
	}

	for _, tt := range []struct{ linter, pattern, want string }{
		{"nothing", "./...", `golyze has no linter "nothing"`},
		{"eqtest", "./missing", "missing"},
		{"eqtest/nothing", "./...", `golyze has no rule "eqtest/nothing"`},
	} {
		if err := lint([]string{tt.linter}, []string{tt.pattern}, &out); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("lint %s %s: got the error %v, want %q", tt.linter, tt.pattern, err, tt.want)
		}
	}
}

// Upstream test code has no module, which every linter has to bear.
func TestLintGOPATH(t *testing.T) {
	register(t)
	gopath := t.TempDir()
	src := filepath.Join(gopath, "src")
	for name, data := range map[string]string{
		"a/a.go": "package a\n\nimport (\n\t\"log/slog\"\n\n\t\"b\"\n)\n\nfunc F() { slog.Info(\"m\", \"k\", b.V, slog.Int(\"i\", 1), \"eq\", b.V == 1) }\n",
		"b/b.go": "package b\n\nvar V = 1\n",
	} {
		if err := writeFile(filepath.Join(src, name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GO111MODULE", "off")
	t.Setenv("GOPATH", gopath)
	t.Setenv("GOFLAGS", "")
	t.Chdir(src)

	var names []string
	for _, l := range linters.All() {
		names = append(names, l.Name)
	}
	var out bytes.Buffer
	if err := lint(names, []string{"./..."}, &out); err != nil {
		t.Fatal(err)
	}
	var got findings.Output
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Untyped) > 0 {
		t.Errorf("untyped: %v", got.Untyped)
	}
	// That the package was linted at all.
	if !slices.ContainsFunc(got.Findings, func(f findings.Finding) bool { return f.Rule == "eqtest/equality" && f.File == "a/a.go" }) {
		t.Errorf("no finding of eqtest/equality: %+v", got.Findings)
	}
}

func TestRelated(t *testing.T) {
	f := findings.Finding{Rule: "staticcheck/ST1019", File: "a.go", Line: 4, Text: "ST1019: twice"}
	at := func(line int, text string) findings.Finding {
		return findings.Finding{Rule: f.Rule, File: f.File, Line: line, Text: "ST1019(related information): " + text}
	}
	got := related(f, "line 5: other import\nb.go:7: declared here\nin another package")
	if want := []findings.Finding{at(5, "other import"), at(4, "declared here"), at(4, "in another package")}; !slices.Equal(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := related(f, ""); got != nil {
		t.Errorf("no note: %+v", got)
	}
}
