package engine

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/pathname"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// lintTree lints dir with its .golyze.yaml through cacheDir ("" for no
// cache) and returns "file:line:col rule text" per issue, sorted, and the
// run's log.
func lintTree(t *testing.T, dir, cacheDir string) ([]string, string) {
	t.Helper()
	out, log, err := tryTree(t, dir, cacheDir, "./...")
	if err != nil {
		t.Fatal(err)
	}
	return out, log
}

// tryTree is lintTree for a run of these targets, which may fail.
func tryTree(t *testing.T, dir, cacheDir string, patterns ...string) ([]string, string, error) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	res, err := Run(Options{Dir: dir, Patterns: patterns, Config: cfg, CacheDir: cacheDir, Log: &log})
	if err != nil {
		return nil, log.String(), err
	}
	var out []string
	for _, is := range res.Issues {
		rel, _ := filepath.Rel(dir, is.Pos.Filename)
		out = append(out, fmt.Sprintf("%s:%d:%d %s %s", rel, is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
	}
	slices.Sort(out)
	return out, log.String(), nil
}

// runFixture copies a fixture of testdata to a temporary directory and
// lints it with the given .golyze.yaml, returning "file:line rule" per issue.
// expectations below are what golangci-lint reported on them, without its limit
// of one issue per line.
func runFixture(t *testing.T, name, golyze string) []string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join("testdata", name)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		writeTree(t, dir, map[string]string{rel: string(b)})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{".golyze.yaml": golyze})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, is := range res.Issues {
		rel, _ := filepath.Rel(dir, is.Pos.Filename)
		out = append(out, fmt.Sprintf("%s:%d %s", rel, is.Pos.Line, is.Rule))
	}
	slices.Sort(out)
	return out
}

// TestLineDirectivePositions checks that issues are placed where
// golangci-lint places them in files with //line directives: at the line a
// directive assigns, unless it names a file other than a .go file or moves
// the file's package clause to another name, and always at the physical
// line for unused.
func TestLineDirectivePositions(t *testing.T) {
	got := runFixture(t, "line-directives", "rules:\n  staticcheck/SA4006: error\n  staticcheck/S1010: error\n  unused/unused-object: error\n")
	want := []string{
		"mid.go:101 staticcheck/SA4006",
		"mid.go:103 staticcheck/S1010",
		"mid.go:12 unused/unused-object",
		"scan.go:11 staticcheck/S1010",
		"scan.go:20 staticcheck/SA4006",
		"scan.go:22 staticcheck/S1010",
		"scan.go:27 unused/unused-object",
		"scan.go:9 staticcheck/SA4006",
		"scan.go:9 unused/unused-object",
		"tmpl.go:11 staticcheck/S1010",
		"tmpl.go:6 unused/unused-object",
		"tmpl.go:9 staticcheck/SA4006",
	}
	if !slices.Equal(got, want) {
		t.Errorf("issues\n%q\nwant\n%q", got, want)
	}
}

// TestPGOCopies checks that the copies go list makes of a PGO main
// package's dependencies are one package: the test passes its *testing.T
// and a lib.T to a package only the test imports.
func TestPGOCopies(t *testing.T) {
	got := runFixture(t, "pgo-copies", "rules:\n  staticcheck/SA4006: error\n")
	want := []string{"cmd/x/main.go:12 staticcheck/SA4006"}
	if !slices.Equal(got, want) {
		t.Errorf("issues %q, want %q", got, want)
	}
}

// TestIgnoredFiles checks that govet still reads a file the build leaves
// out, which golyze parses once for the analyzers that check such files.
func TestIgnoredFiles(t *testing.T) {
	got := runFixture(t, "ignored-files", "rules:\n  govet/directive: error\n")
	want := []string{"debug_plan9.go:3 govet/directive"}
	if !slices.Equal(got, want) {
		t.Errorf("issues %q, want %q", got, want)
	}
}

// TestSyntaxErrorMessage checks that the message of a syntax error leaves the
// position to the finding, also with cgo, below a //line directive, and from
// the cache.
func TestSyntaxErrorMessage(t *testing.T) {
	dir := pathname.Real(t.TempDir())
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules: {}\n",
		"many/a.go":    "package many\n\nfunc {\n\nvar = 1\n",
		"cgo/a.go":     "package cgo\n\nimport \"C\"\n\nfunc F() {\n",
		"line/a.go":    "package line\n\n//line gram.y:100\nfunc F() {\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	want := []string{
		"expected 'IDENT', found '{' (and 1 more errors)",
		"expected '}', found 'EOF'",
		"expected '}', found 'EOF'",
	}
	for _, run := range []string{"first", "cached"} {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, is.Text)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s run: messages %q, want %q", run, got, want)
		}
	}
}

// TestCompileErrorsBelowLineDirective checks that type and syntax errors are
// reported when a //line directive names a file other than Go, as goyacc's
// do: at the position in the file as written, also from the cache. They are
// also reported in a generated file, as goyacc's output is, unless ignores
// matches the whole package.
func TestCompileErrorsBelowLineDirective(t *testing.T) {
	dir := pathname.Real(t.TempDir())
	const generated = "// Code generated by goyacc. DO NOT EDIT.\n\n"
	writeTree(t, dir, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":   "ignores: [\"ignored/**\", \"cause/skip.go\"]\nrules: {}\n",
		"gentypes/a.go":  generated + "package gentypes\n\n//line gram.y:1\nfunc F() { undefined() }\n",
		"gensyntax/a.go": generated + "package gensyntax\n\n//line gram.y:1\nfunc F( {\n}\n",
		// A type error elsewhere does not hide a syntax error, which it follows from.
		"cause/a_gen.go": generated + "package cause\n\nfunc A( {}\n\nfunc C() {}\n",
		"cause/b.go":     "package cause\n\nfunc B( {}\n",
		"cause/c.go":     "package cause\n\nfunc D() { C() }\n",
		"cause/skip.go":  "package cause\n\nfunc E( {}\n",
		// A generated file does not hide an error in the rest of its package.
		"mixed/a.go":   generated + "package mixed\n\nfunc F() { undefined() }\n",
		"mixed/b.go":   "package mixed\n\nfunc G() { undefined() }\n",
		"ignored/a.go": generated + "package ignored\n\nfunc F() { undefined() }\n",
		// cgo's output of these names the grammar below the directive.
		"cgo/a.go":    "package cgo\n\nimport \"C\"\n\n//line gram.y:1\nfunc F() { undefined() }\n",
		"gencgo/a.go": generated + "package gencgo\n\nimport \"C\"\n\n//line gram.y:1\nfunc F() { undefined() }\n",
		"types/a.go":  "package types\n\n//line gram.y:100\nfunc F() {\n\tundefined()\n}\n",
		"syntax/a.go": "package syntax\n\n//line gram.y:100\nfunc F( {\n}\n",
		// Above the package clause, and the same grammar lines as syntax/a.go.
		"syntax/b.go":     "//line gram.y:97\npackage syntax\n\nfunc G( {\n}\n",
		"tests/a.go":      "package tests\n",
		"tests/a_test.go": "package tests\n\n//line gram.y:100\nfunc f() {\n\tundefined()\n}\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	cacheDir := t.TempDir()
	want := []string{
		"cause/a_gen.go:5:9 golyze/syntax",
		"cause/b.go:3:9 golyze/syntax",
		"cause/c.go:3:12 golyze/typecheck",
		"cause/skip.go:3:9 golyze/syntax",
		"cgo/a.go:6:12 golyze/typecheck",
		"gencgo/a.go:8:12 golyze/typecheck",
		"gensyntax/a.go:6:9 golyze/syntax",
		"gentypes/a.go:6:12 golyze/typecheck",
		"mixed/b.go:3:12 golyze/typecheck",
		"syntax/a.go:4:9 golyze/syntax",
		"syntax/b.go:4:9 golyze/syntax",
		"tests/a_test.go:5:2 golyze/typecheck",
		"types/a.go:5:2 golyze/typecheck",
	}
	for _, run := range []string{"first", "cached"} {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			got = append(got, fmt.Sprintf("%s:%d:%d %s", filepath.ToSlash(rel), is.Pos.Line, is.Pos.Column, is.Rule))
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s run: issues %q, want %q", run, got, want)
		}
	}
}
