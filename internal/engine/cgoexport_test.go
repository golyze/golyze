package engine

import (
	"fmt"
	"go/ast"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

// Below the directive by which cgo places its check of an exported function's
// result, its declarations hold structs that the author did not write.
func TestCgoDeclarationsOfExports(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  govet/fieldalignment: error\n",
		"p.go": `package p

// struct s { int x; };
import "C"

type T struct {
	a bool
	b *int
}

//export P
func P(id int) *C.struct_s { return nil }

//export Q
func Q(b bool) *C.struct_s { return nil }
`,
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(t *testing.T) {
		t.Helper()
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: filepath.Join(dir, ".cache"), Fresh: true})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, fmt.Sprintf("%s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
		}
		if want := []string{"p.go:6 govet/fieldalignment"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	t.Run("cgo tool", lint)
	t.Run("go command", func(t *testing.T) {
		// golyze leaves the package to the go command then, whose cache names
		// the files of cgo otherwise.
		t.Setenv("CGO_CFLAGS_DISALLOW", "-none-of-them")
		lint(t)
	})
}

// Nobody wrote cgo's declarations, but an error in them keeps the package from
// compiling. Which of go and golyze made them, and whether go had built the
// package before, must not decide whether the error is reported.
func TestErrorsInCgoDeclarations(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: error\n",
		"generic/p.go": `package p

import "C"

//export F
func F[T any]() {}

//export G
func G[T any]() {}
`,
		// Below the directive for the result of P, the declarations have the
		// name of p.go and lines that have nothing to do with it.
		"below/p.go": `package p

// struct s { int x; };
import "C"

//export P
func P() *C.struct_s { return nil }

//export F
func F[T any]() {}
`,
		"template/p.go": `package p

import "C"

//line g.rl:20
//export F
func F[T any]() {}
`,
		// The message names no place.
		"shadow/p.go": `package p

// int one(int n) { return n; }
import "C"

type bool int

var N = C.one(1)
`,
		"own/p.go": `package p

import "C"

//export F
func F[T any]() {}

func f() int { return "a" }
`,
	}
	writeTree(t, dir, files)
	const cannotInfer = " in the code that cgo generates: in call to F, cannot infer T "
	want := []string{
		"below/p.go:10:8" + cannotInfer + "(declared at below/p.go:10:8)",
		"generic/p.go:6:8" + cannotInfer + "(declared at generic/p.go:6:8)",
		`own/p.go:8:23 cannot use "a" (untyped string constant) as int value in return statement`,
		"shadow/p.go:4:8 in the code that cgo generates: non-boolean condition in if statement",
		"template/p.go:7:1" + cannotInfer + "(declared at template/g.rl:21)",
	}
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(t *testing.T, edited map[string][]byte) {
		t.Helper()
		cache := t.TempDir()
		for _, from := range []string{"the first run", "the cache"} {
			res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cache, Edited: edited})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, is := range res.Issues {
				text := fmt.Sprintf("%s:%d:%d %s", is.Pos.Filename, is.Pos.Line, is.Pos.Column, is.Text)
				got = append(got, filepath.ToSlash(strings.ReplaceAll(text, dir+string(filepath.Separator), "")))
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: got\n%s\nwant\n%s", from, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
	t.Run("cgo tool", func(t *testing.T) { lint(t, nil) })
	t.Run("after go build", func(t *testing.T) {
		cmd := exec.Command("go", "build", "./...")
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "cannot infer T") {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		lint(t, nil)
	})
	t.Run("go command", func(t *testing.T) {
		// golyze leaves the packages to the go command then, whose cache names
		// the files of cgo otherwise.
		t.Setenv("CGO_CFLAGS_DISALLOW", "-none-of-them")
		lint(t, nil)
	})
	t.Run("unsaved", func(t *testing.T) {
		edited := map[string][]byte{}
		for name, text := range files {
			if strings.HasSuffix(name, ".go") {
				edited[filepath.Join(dir, filepath.FromSlash(name))] = []byte(text)
				writeTree(t, dir, map[string]string{name: "package p\n\nimport \"C\"\n"})
			}
		}
		lint(t, edited)
	})
}

// Related information in cgo's own declarations is at its finding's place, not
// at the line of the author's file that cgo's directive for a result check
// gives the code below it.
func TestRelatedInformationInCgoDeclarations(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	found := false
	GoRules, IsWorker = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		var own, cgos token.Pos
		for _, f := range pass.Files {
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "F" {
					own = fn.Name.Pos()
				}
			}
		}
		for _, f := range pass.Files {
			if !strings.Contains(filepath.Base(pass.Fset.PositionFor(f.Package, false).Filename), "gotypes") {
				continue
			}
			// A place that a directive gives another line of p.go than F's,
			// where it would show as a second finding.
			ast.Inspect(f, func(n ast.Node) bool {
				if n == nil {
					return false
				}
				if at := pass.Fset.Position(n.Pos()); filepath.Base(at.Filename) == "p.go" && at.Line != pass.Fset.Position(own).Line {
					cgos = n.Pos()
				}
				return true
			})
		}
		if own.IsValid() && cgos.IsValid() {
			found = true
			pass.Report(analysis.Diagnostic{Pos: own, Message: "found", Related: []analysis.RelatedInformation{{Pos: cgos, Message: "declared here"}}})
		}
		return nil, nil
	}}}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/r: error\n",
		"p.go": `package p

// struct s { int x; };
import "C"

//export P
func P() *C.struct_s { return nil }

func F() {}
`,
	})
	got, _ := lintTree(t, dir, "")
	if !found {
		t.Fatal("no place in cgo's declarations that a directive gives p.go")
	}
	// The related information takes the line of the finding, which keeps one.
	if want := []string{"p.go:9:6 local/r found"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
