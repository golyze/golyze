package check

import (
	"bytes"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const skimSrc = `package p

import "fmt"

type S struct{ A int }

var fs = [...]func(){f1, f2}

var lit = func() int { return len("}") }

var m = map[string]func(){"a": nil}

func f1() { fmt.Println("{", '}', ` + "`}`" + `) /* } */ // }
}

func f2() struct{ B int } { return struct{ B int }{} }

func f3() interface{ M() } { return nil }

func G[T interface{ ~int }](x T) (r T) {
	if x > 0 {
		return x
	}
	return
}

func (s *S) M() map[string]struct{} {
	return map[string]struct{}{}
}

func asm(x int) int

func f4() func() { return func() {} }

func newLike(x S) *S {
	// kept: the driver reads it
	return &x
}

const N = len(fs)
`

func TestBlankBodies(t *testing.T) {
	out := BlankBodies([]byte(skimSrc))
	if len(out) != len(skimSrc) || bytes.Count(out, []byte("\n")) != strings.Count(skimSrc, "\n") {
		t.Fatal("blanking must keep every offset and line")
	}
	got := string(out)
	for _, gone := range []string{`fmt.Println`, `return struct{ B int }{}`, `return nil`, `if x > 0`, `return map[string]struct{}{}`, `return func() {}`, `if x > 0`} {
		if strings.Contains(got, gone) {
			t.Errorf("body %q was kept", gone)
		}
	}
	for _, kept := range []string{`[...]func(){f1, f2}`, `func() int { return len("}") }`, `map[string]func(){"a": nil}`, `func asm(x int) int`, `func f2() struct{ B int } {`, `const N = len(fs)`, `return &x
}`} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q was blanked:\n%s", kept, got)
		}
	}
	if string(BlankBodies([]byte("package p\nfunc f() {"))) != "package p\nfunc f() {" {
		t.Error("an unbalanced body must be left for the parser to report")
	}
}

// TestBlankBodiesBuffer checks that a buffer used before changes nothing.
func TestBlankBodiesBuffer(t *testing.T) {
	want := string(BlankBodies([]byte(skimSrc)))
	for _, buf := range [][]byte{nil, make([]byte, 3), bytes.Repeat([]byte("x"), 2*len(skimSrc))} {
		if got := string(blankBodies([]byte(skimSrc), buf)); got != want {
			t.Errorf("with a buffer of %d bytes:\n%s", len(buf), got)
		}
	}
}

// TestBlankBodiesKeepsTypes checks the API of real packages: their
// declarations, type-checked without bodies, must come out the same from
// the blanked source.
func TestBlankBodiesKeepsTypes(t *testing.T) {
	srcs := map[string]string{"skim": skimSrc}
	for _, dir := range []string{"strings", "go/ast", "net/http", "encoding/json"} {
		//golyze:ignore staticcheck/SA1019 a test binary runs on the machine that built it
		files, _ := filepath.Glob(filepath.Join(runtime.GOROOT(), "src", dir, "*.go"))
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			srcs[name] = string(b)
		}
	}
	for name, src := range srcs {
		if !strings.HasPrefix(src, "package ") && !strings.Contains(src, "\npackage ") {
			continue
		}
		want := declTypes(t, name, []byte(src))
		got := declTypes(t, name, BlankBodies([]byte(src)))
		if want != got {
			t.Errorf("%s: declarations differ after blanking:\n--- source\n%s\n--- blanked\n%s", name, want, got)
		}
	}
}

func declTypes(t *testing.T, name string, src []byte) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var b strings.Builder
	for _, d := range f.Decls {
		pos := fset.Position(d.Pos())
		end := fset.Position(d.End())
		b.WriteString(pos.String() + "-" + end.String() + "\n")
		if fd, ok := d.(*ast.FuncDecl); ok {
			b.WriteString(types.ExprString(fd.Type) + "\n")
		}
	}
	// A single file of a package may not check alone; only the skim
	// fixture is checked, the rest compares declarations and positions.
	if !strings.HasPrefix(name, "skim") {
		return b.String()
	}
	conf := types.Config{IgnoreFuncBodies: true, Importer: importer.Default(), Error: func(error) {}}
	pkg, _ := conf.Check("p", fset, []*ast.File{f}, nil)
	for _, n := range pkg.Scope().Names() {
		o := pkg.Scope().Lookup(n)
		b.WriteString(n + " " + o.Type().String() + " " + fset.Position(o.Pos()).String() + "\n")
	}
	return b.String()
}

// TestBlankBodiesBytes compares the byte reader with the scanner on edge
// cases, and on every Go file under the directories GOLYZE_SKIM_CORPUS
// lists (separated by the path list separator), such as GOROOT/src and a
// module cache.
func TestBlankBodiesBytes(t *testing.T) {
	compare := func(name string, src []byte) bool {
		got, ok := blankBodiesBytes(src, nil)
		if !ok {
			return false
		}
		if want := blankBodiesScanner(src); !bytes.Equal(got, want) {
			t.Errorf("%s: the byte reader and the scanner differ", name)
		}
		return true
	}
	for _, src := range []string{
		skimSrc,
		"package p\nfunc f() {}",
		"package p\nvar x = 1 /* a */ ; func f() { x++ }",
		"package p\nvar x = 1 /* a\n */ func f() { x++ }",
		"package p\nvar x = 1 // a\nfunc f() { x++ }",
		"package p\nvar x = 1 /* a */ // b\nfunc f() { x++ }",
		"package p\nvar x = y /* a */ + 1\nfunc f() { x++ }",
		"package p\nfunc f() { return }\nfunc g() int { return 0x1e+2 }",
		"package p\nvar s = []string{`a\n}`, \"}\\\"\", '\\''}\nfunc f() {}",
		"package p\nfunc f() (struct{ a int }) { return struct{ a int }{} }\nfunc g() interface{ M() } {}",
		"package p\nvar f = func() {}\nfunc (r *T) M(x ...int) { x-- }\nfunc h() { a := .5; _ = a }",
		"package p\nfunc f() { return &T{} }\nfunc g() { }",
		"package p\nfunc f() {",
		"package p\nfunc f[T any]() {}\nvar _ = [...]func(){f[int]}",
		"package p\n\nfunc f() {}\n\n//go:noinline\nfunc g() {}\n",
	} {
		if !compare(src, []byte(src)) {
			t.Errorf("%q: the byte reader fell back", src)
		}
	}
	for _, src := range []string{"package p\nvar é = 1\nfunc f() {}", "package p\n/* open", "package p\nvar s = \"open\n"} {
		if _, ok := blankBodiesBytes([]byte(src), nil); ok {
			t.Errorf("%q: read, want a fall back", src)
		}
	}
	corpus := os.Getenv("GOLYZE_SKIM_CORPUS")
	if corpus == "" {
		return
	}
	var files, fellBack int
	for _, root := range filepath.SplitList(corpus) {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			files++
			if !compare(path, src) {
				fellBack++
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d files, %d left to the scanner", files, fellBack)
}
