package check

import (
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"
	"testing"
)

const elideSrc = `package p

type T struct{ A, B int }

var (
	plain    = T{1, 2}
	pointer  = &T{A: 1}
	paren    = (T{})
	slice    = []T{{1, 2}, {3, 4}}
	fixed    = [3]int{1, 2, 3}
	counted  = [...]int{1, 2, 3, 9: 4}
	mapped   = map[string]int{"a": 1}
	typed T  = T{5, 6}
	fn       = func() int { return len(counted) }
)

const (
	fixedLen   = len(fixed)
	countedLen = len(counted)
)
`

// TestElideVarElementsKeepsTypes checks that eliding the elements of
// package-level composite literals leaves every package-level object's
// type, and every constant's value, as it was.
func TestElideVarElementsKeepsTypes(t *testing.T) {
	pkgs := map[string][]string{"elide": nil}
	for _, path := range []string{"unicode", "time", "go/token", "encoding/json", "text/template/parse", "net/url"} {
		bp, err := build.Default.Import(path, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range bp.GoFiles {
			pkgs[path] = append(pkgs[path], filepath.Join(bp.Dir, f))
		}
	}
	for path, names := range pkgs {
		want := scopeTypes(t, path, names, false)
		got := scopeTypes(t, path, names, true)
		if want != got {
			t.Errorf("%s: package-level objects differ after eliding:\n--- source\n%s\n--- elided\n%s", path, want, got)
		}
	}
}

func scopeTypes(t *testing.T, path string, names []string, elide bool) string {
	t.Helper()
	fset := token.NewFileSet()
	var files []*ast.File
	parse := func(name string, src any) {
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if elide {
			elideVarElements(f)
		}
		files = append(files, f)
	}
	if names == nil {
		parse("elide.go", elideSrc)
	}
	for _, name := range names {
		parse(name, nil)
	}
	var errs []string
	conf := types.Config{IgnoreFuncBodies: true, Importer: importer.Default(), Error: func(err error) { errs = append(errs, err.Error()) }}
	pkg, _ := conf.Check(path, fset, files, nil)
	if len(errs) > 0 && !elide {
		t.Fatalf("%s: %s", path, strings.Join(errs, "\n"))
	}
	var b strings.Builder
	for _, n := range pkg.Scope().Names() {
		o := pkg.Scope().Lookup(n)
		b.WriteString(n + " " + o.Type().String())
		if c, ok := o.(*types.Const); ok {
			b.WriteString(" = " + c.Val().ExactString())
		}
		b.WriteString("\n")
	}
	return b.String()
}
