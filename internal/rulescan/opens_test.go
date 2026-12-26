package rulescan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

func TestOpening(t *testing.T) {
	const src = `package rule

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{
	{Name: "a", Run: func(pass *analysis.Pass) (any, error) { return read("x") }},
	{Name: "b", Run: func(pass *analysis.Pass) (any, error) { return pass.ReadFile("x") }},
	{Name: "c", Run: func(pass *analysis.Pass) (any, error) {
		_, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x", 0)
		return filepath.Join("a", "b"), err
	}},
	{Name: "d", Run: func(pass *analysis.Pass) (any, error) {
		return parser.ParseFile(token.NewFileSet(), "x.go", nil, 0) // rule 3
	}},
	{Name: "e", Run: func(pass *analysis.Pass) (any, error) { return nil, nil }, Requires: []*analysis.Analyzer{inner}},
	{Name: "f", Run: func(pass *analysis.Pass) (any, error) { return option, nil }},
}

var inner = &analysis.Analyzer{Name: "inner", Run: func(pass *analysis.Pass) (any, error) {
	return os.Getenv("X"), nil // rule 4
}}

var option string

func read(name string) (any, error) {
	open := os.ReadFile // rule 0
	if f, err := os.Open(name); err == nil { // rule 0
		return nil, f.Close()
	}
	return open(name)
}

func unused() { _, _ = os.ReadFile("x") }
`
	dir := module(t)
	file := filepath.Join(dir, "opens", "rule.go")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Scan(load.Options{Dir: dir, Patterns: []string{"./opens"}})
	if err != nil {
		t.Fatal(err)
	}
	var want, got []string
	for i, line := range strings.Split(src, "\n") {
		if _, rule, ok := strings.Cut(line, "// rule "); ok {
			want = append(want, fmt.Sprintf("rule %s, line %d", rule, i+1))
		}
	}
	for _, o := range res.Opening {
		for _, use := range o.Uses {
			got = append(got, fmt.Sprintf("rule %d, line %s", o.Rule, strings.Split(strings.TrimPrefix(use, file+":"), ":")[0]))
		}
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q\n%+v", got, want, res.Opening)
	}
}
