package suppress

import (
	"strings"
	"testing"
)

// The line of the finding ends with FINDING, and want is the text around the
// comment, or empty when there is no place for one.
func TestSpots(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"end of a line":             {"package p\n\nvar x = 1FINDING\n", "var x = 1 COMMENT\n"},
		"last line without its end": {"package p\n\nvar x = 1FINDING", "var x = 1 COMMENT"},
		"comment inside the line":   {"package p\n\nvar x /* of p */ = 1FINDING\n", "= 1 COMMENT\n"},
		"end of a string":           {"package p\n\nvar x = `a\nb`FINDING\n", "b` COMMENT\n"},
		"inside a string":           {"package p\n\nfunc f() {\n\tg(1, `a\nbFINDING\nc`)\n}\n", "{\n\tCOMMENT\n\tg(1"},
		"closing parenthesis":       {"package p\n\nfunc f() {\n\tg(\n\t\t1,\n\t) // cFINDING\n\th()\n}\n\n// A.\nvar a int\n", "{\n\tCOMMENT\n\tg(\n"},
		"end of a block":            {"package p\n\nfunc f() {\n\tif x {\n\t\tg()\n\t} // cFINDING\n}\n", "{\n\tCOMMENT\n\tif x {\n"},
		"comment above a statement": {"package p\n\nfunc f() {\n\t// aFINDING\n\t// b\n\tg()\n}\n", "{\n\tCOMMENT\n\t// a\n"},
		"comment over lines":        {"package p\n\nfunc f() {\n\t/* a\n\tbFINDING\n\tc\n\td\n\t*/\n\tg()\n}\n", "{\n\tCOMMENT\n\t/* a\n"},
		"after comment over lines":  {"package p\n\nfunc f() {\n\tg(1, /* a\n\tb */ 2) // cFINDING\n}\n", "{\n\tCOMMENT\n\tg(1"},
		"comment that ends a list":  {"package p\n\nvar x = []int{\n\t1,\n\t// aFINDING\n}\n", "\nCOMMENT\nvar x"},
		"doc comment":               {"package p\n\n// AFINDING\n// b.\nfunc A() {}\n", "// b.\nCOMMENT\nfunc A"},
		"group of a constant":       {"package p\n\nconst (\n\tA = iota // aFINDING\n)\n", "(\n\tCOMMENT\n\tA"},
		"lint:ignore":               {"package p\n\nfunc f() {\n\t//lint:ignore SA1 r\n\tg() // cFINDING\n}\n", "{\n\tCOMMENT\n\t//lint:ignore"},
		"below a //nolint":          {"package p\n\nfunc f() {\n\tg() //nolint\n\th() // cFINDING\n}\n", "//nolint\n\tCOMMENT\n\th()"},
		"between two strings":       {"package p\n\nfunc f() {\n\tg(`a\nb`, `cFINDING\nd`)\n}\n", "{\n\tCOMMENT\n\tg(`a\n"},
		"second comment":            {"package p\n\n// A.\nvar x = 1\n\nfunc f() {\n\t// aFINDING\n\tg()\n}\n", "{\n\tCOMMENT\n\t// a\n"},
		"covered on another line":   {"package p\n\nvar x = 1 //golyze:ignore a/b r\nvar y = 1FINDING\n", "var y = 1 COMMENT\n"},
		"other rule":                {"package p\n\nvar x = 1 //golyze:ignore a/c rFINDING\n", "\nCOMMENT\nvar x"},
		"comment with a mistake":    {"package p\n\nvar x = 1 // golyze:ignore a/bFINDING\n", "\nCOMMENT\nvar x"},
		"whole file with a mistake": {"//golyze:ignore-file a/b, r\npackage p\n\nvar x = 1FINDING\n", "var x = 1 COMMENT\n"},
		"package clause":            {"package pFINDING\n", "package p COMMENT\n"},

		"commented package clause": {"package p // cFINDING\n", ""},
		"above the clause":         {"// Package p.FINDING\npackage p\n", ""},
		"no code below":            {"package p\n\nfunc f() {\n\tg()\n\t// endFINDING\n}\n", ""},
		"end of the file":          {"package p\n\n// endFINDING\n", ""},
		"covered at the end":       {"package p\n\nvar x = 1 //golyze:ignore a/bFINDING\n", ""},
		"covered from above":       {"package p\n\n//golyze:ignore a/c,a/b\nvar x = 1FINDING\n", ""},
		"covered file":             {"//golyze:ignore-file a/b\npackage p\n\nvar x = 1FINDING\n", ""},
		"C code":                   {"package p\n\n// int x;FINDING\nimport \"C\"\n", ""},
		"import of C":              {"package p\n\n// int x;\nimport \"C\" // cFINDING\n", ""},
		"line directive":           {"package p\n\n//line a.go:1\nvar x = 1FINDING\n", ""},
		"syntax error":             {"package p\n\nvar x = = 1FINDING\n", ""},
	} {
		for _, end := range []string{"\n", "\r\n"} {
			before, _, _ := strings.Cut(tc.src, "FINDING")
			src := strings.ReplaceAll(strings.Replace(tc.src, "FINDING", "", 1), "\n", end)
			at, ok := ReadSpots([]byte(src)).For("a/b", strings.Count(before, "\n")+1)
			if !ok {
				if tc.want != "" {
					t.Errorf("%s: no place in\n%s", name, src)
				}
				continue
			}
			got, want := string(at.Insert([]byte(src), "COMMENT")), strings.ReplaceAll(tc.want, "\n", end)
			if tc.want == "" || strings.Count(got, want) != 1 || strings.Count(got, "\n")-strings.Count(got, "\r\n") != map[string]int{"\n": strings.Count(got, "\n")}[end] {
				t.Errorf("%s: got\n%q\nwant in it\n%q", name, got, want)
			}
		}
	}
}
