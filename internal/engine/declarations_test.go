package engine

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestDeclarationsAt(t *testing.T) {
	const src = "package a\n\n// Doc.\n//directive\nfunc A() {}\n"
	at := func(src string, comments bool) string {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "/dir/a.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		d := &declarations{fset: fset, comments: comments, read: func(string) ([]byte, error) { return []byte(src), nil }}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "A" {
				return string(d.at(nil, fn.Name.Pos(), false))
			}
		}
		t.Fatal("no A")
		return ""
	}
	for _, tc := range []struct {
		name, from, to  string
		moves, comments bool // whether it differs without and with comments
	}{
		{"line above", "// Doc.", "var x int\n\n// Doc.", false, false},
		{"body", "{}", "{\n\tprintln()\n}", false, false},
		{"comment", "//directive", "//other", false, true},
		{"first line of a comment", "// Doc.", "// Docs.", false, false},
		{"prose added", "// Doc.", "// Doc.\n// More of it.", false, false},
		{"deprecated", "// Doc.", "// Doc.\n//\n// Deprecated: use B.", false, true},
		{"mark with a space", "// Doc.", "// @contextcheck(req_has_ctx)", false, true},
		{"nolint without a colon", "// Doc.", "// nolint all of it", false, true},
		{"comment removed", "// Doc.\n//directive\n", "", false, true},
		{"comment apart", "//directive\n", "//directive\n\n", false, true},
		{"block comment", "// Doc.\n//directive\n", "/*\nDoc\n*/\n", false, true},
		{"end of the line", "{}", "{} // nosec", false, true},
		{"prose at the end of the line", "{}", "{} // does nothing", false, false},
		{"column", "func A", "func  A", true, true},
		{"line directive", "//directive", "//line other.go:7", true, true},
	} {
		edited := strings.Replace(src, tc.from, tc.to, 1)
		if edited == src {
			t.Fatalf("%s: nothing edited", tc.name)
		}
		if got := at(src, false) != at(edited, false); got != tc.moves {
			t.Errorf("%s: differs %v without comments, want %v", tc.name, got, tc.moves)
		}
		if got := at(src, true) != at(edited, true); got != tc.comments {
			t.Errorf("%s: differs %v with comments, want %v", tc.name, got, tc.comments)
		}
	}
	above := func(comment string) string {
		return at(strings.Replace(src, "// Doc.\n//directive\n", comment, 1), true)
	}
	if above("/*\nDeprecated: use B.\n\nx y\n*/\n") == above("/*\nDeprecated: use C.\n\nx y\n*/\n") {
		t.Error("an edit of a mark inside a block comment changes nothing")
	}
	if above("// Deprecated: use B\n// or C.\n") == above("// Deprecated: use B\n// or D.\n") {
		t.Error("an edit of the second line of a mark changes nothing")
	}
}

func TestDeclarationsAtGroup(t *testing.T) {
	at := func(src string) string {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "/dir/a.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		d := &declarations{fset: fset, comments: true, read: func(string) ([]byte, error) { return []byte(src), nil }}
		var found string
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "B" {
				found = string(d.at(nil, id.Pos(), false))
			}
			return true
		})
		if found == "" {
			t.Fatal("no B")
		}
		return found
	}
	const mark = "// Deprecated: use C.\n"
	for _, src := range []string{
		"package a\n\nconst (\n\tA = 1\n\tB = 2\n)\n",
		"package a\n\nvar (\n\tA    int\n\tX, B int\n)\n",
		"package a\n\ntype (\n\tA int\n\tB int\n)\n",
	} {
		marked := strings.Replace(src, "\n\n", "\n\n"+mark, 1)
		if at(src) == at(marked) {
			t.Errorf("a mark above the group changes nothing in\n%s", src)
		}
		if at(src) != at(strings.Replace(src, "\n\n", "\n\n// Prose.\n", 1)) {
			t.Errorf("prose above the group counts in\n%s", src)
		}
		if at(marked) == at(strings.Replace(src, "(\n", "(\n\t"+mark, 1)) {
			t.Errorf("a mark moved from the group to its first name changes nothing in\n%s", src)
		}
	}
}

func TestDeclarationsStill(t *testing.T) {
	const src = "package a\n\n//line gen.y:40\nfunc A() {}\n\nfunc B() {}\n"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "/dir/a.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("a", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	in := func(src string) *declarations {
		return &declarations{fset: fset, read: func(string) ([]byte, error) { return []byte(src), nil }}
	}
	// A directive can give a line the number it has anyway.
	same := strings.Replace(src, "gen.y:40", "gen.y:4", 1)
	if f, err = parser.ParseFile(fset, "/dir/same.go", same, 0); err != nil {
		t.Fatal(err)
	}
	if s, ok := in(same).shown(types.NewFunc(f.Decls[0].(*ast.FuncDecl).Name.Pos(), nil, "A", nil), map[int]bool{4: true}); !ok || in(src).still("/dir", s) {
		t.Errorf("still there after an edit of the directive: %+v", s)
	}
	a, b := pkg.Scope().Lookup("A"), pkg.Scope().Lookup("B")
	if s, ok := in(src).shown(b, map[int]bool{5: true}); ok {
		t.Errorf("B shown on line 5: %+v", s)
	}
	for _, line := range []int{4, 40} { // as written and by the directive
		s, ok := in(src).shown(a, map[int]bool{line: true})
		if !ok {
			t.Fatalf("A not shown on line %d", line)
		}
		for edited, want := range map[string]bool{
			src: true,
			strings.Replace(src, "func B() {}", "func B() { println() }", 1): true,
			strings.Replace(src, "func A", "\nfunc A", 1):                    false,
			strings.Replace(src, "gen.y:40", "gen.y:41", 1):                  false,
			"package a\n": false,
		} {
			if got := in(edited).still("/dir", s); got != want {
				t.Errorf("still there is %v, want %v, in\n%s", got, want, edited)
			}
		}
	}
}

func TestDeclarationsStillIdenticalLine(t *testing.T) {
	const src = "package a\n\ntype X struct {\n\tName string\n}\n"
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "/dir/a.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("a", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	in := func(src string) *declarations {
		return &declarations{fset: fset, read: func(string) ([]byte, error) { return []byte(src), nil }}
	}
	field := pkg.Scope().Lookup("X").Type().Underlying().(*types.Struct).Field(0)
	s, ok := in(src).shown(field, map[int]bool{4: true})
	if !ok {
		t.Fatal("Name not shown on line 4")
	}
	if !in(src+"\ntype Y int\n").still("/dir", s) {
		t.Error("not there after an edit below it")
	}
	if in(strings.Replace(src, "type X", "type W struct {\n\tName string\n}\n\ntype X", 1)).still("/dir", s) {
		t.Error("still there after W.Name took its line")
	}
}

func TestLinesShown(t *testing.T) {
	for text, want := range map[string][]int{
		"error is not nil (lines [12 14]) but it returns nil": {12, 14},
		"declared at a.go:12:3":                               {3, 12},
		"declared at a.go#L12":                                {12},
		"see line12":                                          {12},
		"12":                                                  {12},
		"use net/http.NewRequestWithContext":                  nil,
		"Function TestV2_10 misses the call to Parallel": nil,
		"int64, 2nd, sqlite3 and π3":                     nil,
	} {
		for name, got := range map[string]map[int]bool{
			"text":    linesShown([]report.Issue{{Linter: "local", Text: text}}, nil),
			"unshown": linesShown(nil, []Unshown{{Rule: "local/x", Text: text}}),
		} {
			if got := slices.Sorted(maps.Keys(got)); !slices.Equal(got, want) {
				t.Errorf("%s %q: %v, want %v", name, text, got, want)
			}
		}
		if got := linesShown([]report.Issue{{Linter: "govet", Text: text}}, []Unshown{{Rule: "govet/x", Text: text}}); len(got) > 0 {
			t.Errorf("%q counts for a rule that is no Go rule", text)
		}
	}
}
