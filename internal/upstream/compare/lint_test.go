package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/upstream/findings"
)

func TestLint(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		if err := writeFile(filepath.Join(dir, name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	// Two findings on one line, of which `golyze run` shows one, and a rule file
	// that turns their rules off.
	write("m.go", "package m\n\nfunc F(a bool) bool { return a == true && a == true }\n")
	write("golyze.yaml", "rules:\n  revive/bool-literal-in-expr: off\n")
	write("broken/b.go", "package broken\n\nvar x int = \"\"\n")
	t.Chdir(dir)

	var out bytes.Buffer
	if err := lint([]string{"revive"}, []string{"./..."}, &out); err != nil {
		t.Fatal(err)
	}
	var got findings.Output
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := lint([]string{"revive/bool-literal-in-expr"}, []string{"."}, &out); err != nil {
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
		if f.Rule == "revive/bool-literal-in-expr" && f.File == "m.go" && f.Line == 3 {
			n++
		}
	}
	if n != 2 {
		t.Errorf("got %d findings of revive/bool-literal-in-expr, want 2: %+v", n, got.Findings)
	}
	if want := []string{"broken/b.go"}; !reflect.DeepEqual(got.Untyped, want) {
		t.Errorf("untyped %v, want %v", got.Untyped, want)
	}

	for _, tt := range []struct{ linter, pattern, want string }{
		{"nothing", "./...", `golyze has no linter "nothing"`},
		{"revive", "./missing", "missing"},
		{"revive/nothing", "./...", `golyze has no rule "revive/nothing"`},
	} {
		if err := lint([]string{tt.linter}, []string{tt.pattern}, &out); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("lint %s %s: got the error %v, want %q", tt.linter, tt.pattern, err, tt.want)
		}
	}
}

// Upstream test code has no module, which every linter has to bear.
func TestLintGOPATH(t *testing.T) {
	gopath := t.TempDir()
	src := filepath.Join(gopath, "src")
	for name, data := range map[string]string{
		"a/a.go": "package a\n\nimport (\n\t\"log/slog\"\n\n\t\"b\"\n)\n\nfunc F() { slog.Info(\"m\", \"k\", b.V, slog.Int(\"i\", 1)) }\n",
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
	if !slices.ContainsFunc(got.Findings, func(f findings.Finding) bool { return f.Rule == "sloglint/slog-style" && f.File == "a/a.go" }) {
		t.Errorf("no finding of sloglint/slog-style: %+v", got.Findings)
	}
}
