package linters

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// TestDupwordBrokenStrings: dupword prints a line to stdout for a string that
// it cannot unquote, which breaks the output of `golyze run --format json`.
func TestDupwordBrokenStrings(t *testing.T) {
	const good = "package p\n\n// F has the the word.\nfunc F() string { return \"in in\" }\n"
	want := []string{"Duplicate words (the) found", "Duplicate words (in) found"}
	for name, broken := range map[string]string{
		"none":                    "",
		"not terminated":          "\nvar x = \"\n",
		"raw, not terminated":     "\nvar x = `a a\n",
		"unknown escape sequence": "\nvar x = \"\\q\"\n",
		"import without a path":   "\nimport\n",
	} {
		t.Run(name, func(t *testing.T) {
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, "p.go", good+broken, parser.ParseComments|parser.AllErrors)
			if (err != nil) != (broken != "") {
				t.Fatalf("parsing: %v", err)
			}
			files := []*ast.File{f}
			var got []string
			pass := &analysis.Pass{
				Fset: fset, Files: files,
				ResultOf: map[*analysis.Analyzer]any{inspect.Analyzer: inspector.New(files)},
				Report:   func(d analysis.Diagnostic) { got = append(got, d.Message) },
			}
			printed := stdoutOf(t, func() {
				if _, err := Get("dupword").Checks[0].Analyzer.Run(pass); err != nil {
					t.Error(err)
				}
			})
			if printed != "" {
				t.Errorf("printed %q", printed)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

// stdoutOf returns what f prints to stdout, which has to fit in a pipe.
func stdoutOf(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	was := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = was }()
	f()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}
