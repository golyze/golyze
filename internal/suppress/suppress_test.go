package suppress

import (
	"fmt"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"
)

func parseSource(t *testing.T, src string) []*Comment {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	return Parse(fset, f)
}

// TestCovers marks each line the one comment of a file covers with a leading
// "+".
func TestCovers(t *testing.T) {
	for name, marked := range map[string]string{
		"end of line": `
 package p
 func f() {
+	g() //golyze:ignore a/b
 	g()
 }`,
		"end of a line inside a call": `
 package p
 func f() {
 	g(1,
+		2, //golyze:ignore a/b
 		3)
 }`,
		"after an opening brace": `
 package p
 func f() {
+	if x { //golyze:ignore a/b
 		g()
 	}
 }`,
		"where code only starts": `
 package p
 func f() {
+	for { //golyze:ignore a/b
 		g()
 	}
 }`,
		"after a closing brace": `
 package p
 var x = []int{
 	1,
+} //golyze:ignore a/b
 var y int`,
		"call over several lines": `
 package p
 func f() {
+	//golyze:ignore a/b
+	g(1,
+		h(2,
+			3),
+	)
 	g()
 }`,
		"struct field": `
 package p
 type T struct {
 	a int
+	//golyze:ignore a/b
+	b struct {
+		c int
+	}
 	d int
 }`,
		"field with a doc comment": `
 package p
 type T struct {
 	a int
+	// b is a field.
+	//golyze:ignore a/b
+	b int
 	d int
 }`,
		"interface method": `
 package p
 type I interface {
 	A()
+	//golyze:ignore a/b
+	B(
+		int,
+	)
 	C()
 }`,
		"parameter": `
 package p
 func f(
 	a int,
+	//golyze:ignore a/b
+	b,
+	c int,
 	d int,
 ) {
 }`,
		"map element": `
 package p
 var m = map[string]int{
 	"a": 1,
+	//golyze:ignore a/b
+	"b": f(
+		2),
 	"c": 3,
 }`,
		"argument": `
 package p
 var x = f(
 	1,
+	//golyze:ignore a/b
+	g(
+		2),
 	3)`,
		"function literal as an argument": `
 package p
 var x = f(
 	1,
+	//golyze:ignore a/b
+	func() {
 		g()
+	},
 	3)`,
		"operand": `
 package p
 var x = 1 +
+	//golyze:ignore a/b
+	2 +
 	3`,
		"case clause": `
 package p
 func f() {
 	switch x {
+	//golyze:ignore a/b
+	case 1,
+		2:
 		g()
 		h()
 	case 3:
 		g()
 	}
 }`,
		"select case": `
 package p
 func f() {
 	select {
+	//golyze:ignore a/b
+	case <-c:
 		g()
 	default:
 	}
 }`,
		"function with a doc comment": `
 package p
+// F does.
+//
+// It is long.
+//
+//golyze:ignore a/b
+func F(
+	a int,
+) {
 	g()
+}
 func G() {}`,
		"group of a doc comment, in the middle": `
 package p
+// F does.
+//golyze:ignore a/b
+// It is long.
+func F() {}
 func G() {}`,
		"type declaration with a doc comment": `
 package p
+// T is a type.
+//golyze:ignore a/b
+type T struct {
+	a int
+}
 type U int`,
		"type in a group with a doc comment": `
 package p
 type (
+	// T is a type.
+	//golyze:ignore a/b
+	T int
 	U int
 )`,
		"variable in a group with a doc comment": `
 package p
 var (
 	a = 1
+	// b is a list.
+	//golyze:ignore a/b
+	b = []int{
+		1,
+	}
 	c = 2
 )`,
		"group of declarations": `
 package p
+//golyze:ignore a/b
+var (
+	a = 1
+	b = 2
+)
 var c = 1`,
		"if with else": `
 package p
 func f() {
+	//golyze:ignore a/b
+	if x := g(
+		1); x {
 		g()
+	} else if y {
 		g()
+	} else {
 		g()
+	}
 	g()
 }`,
		"else": `
 package p
 func f() {
 	if x {
 		g()
+		//golyze:ignore a/b
+	} else {
 		g()
+	}
 }`,
		"for": `
 package p
 func f() {
+	//golyze:ignore a/b
+	for i := range x {
 		g()
+	}
 }`,
		"switch": `
 package p
 func f() {
+	//golyze:ignore a/b
+	switch x {
 	case 1:
 		g()
+	}
 }`,
		"one-line function literal": `
 package p
 func f() {
+	//golyze:ignore a/b
+	defer func() { g(p) }()
 	g()
 }`,
		"function literal over several lines": `
 package p
 func f() {
+	//golyze:ignore a/b
+	defer func() {
 		g(p)
+	}()
 	g()
 }`,
		"comment lines between, only from the comment on": `
 package p
 func f() {
 	// Before.
+	//golyze:ignore a/b
+	// After.
+	/*
+	And
+
+	more.
+	*/
+	g()
 	g()
 }`,
		"block comment before the code": `
 package p
 func f() {
+	//golyze:ignore a/b
+	/* x */ g()
 	g()
 }`,
		"after a comment at the end of a line": `
 package p
 func f() {
 	g() // about g
+	//golyze:ignore a/b
+	h()
 }`,
		"raw string": "\n package p\n+//golyze:ignore a/b\n+var x = `\n+\n+`\n var y = 1",
		"whole file": `
+
+//golyze:ignore-file a/b
+
+// Package p does.
+package p
+func f() {
+	g()
+}`,
		"line directive": `
 package p
 //line other.go:100
 func f() {
+	//golyze:ignore a/b
+	g()
 	g()
 }`,
	} {
		t.Run(name, func(t *testing.T) {
			var src, want []string
			for l := range strings.SplitSeq(strings.TrimPrefix(marked, "\n"), "\n") {
				if l == "" {
					l = " "
				}
				src = append(src, l[1:])
				want = append(want, l)
			}
			for _, end := range []string{"\n", "\r\n"} {
				cs := parseSource(t, strings.Join(src, end)+end)
				if len(cs) != 1 || len(cs[0].Problems) > 0 {
					t.Fatalf("with %q: got %+v", end, cs)
				}
				if at := cs[0].Pos.Line; at > len(src) || !strings.Contains(src[at-1], "//golyze:") {
					t.Errorf("with %q: the comment is on line %d", end, at)
				}
				var got []string
				for i, l := range src {
					mark := " "
					if cs[0].Covers(i + 1) {
						mark = "+"
					}
					got = append(got, mark+l)
				}
				if !slices.Equal(got, want) {
					t.Errorf("with %q: got\n%s\nwant\n%s", end, strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			}
		})
	}
}

func TestParse(t *testing.T) {
	const above = "no code starts on the next line (put the comment directly above the code, or at the end of its line)"
	for name, tc := range map[string]struct {
		src  string
		want string // rules at their columns or the place of a comment without one, reason and problems
	}{
		"one rule":                       {"package p\n\n//golyze:ignore a/b\nvar x int\n", `a/b@17 ""`},
		"several rules, reason":          {"package p\n\n//golyze:ignore a/b,c/d,e/f why, see #1\nvar x int\n", `a/b@17 c/d@21 e/f@25 "why, see #1"`},
		"spaces":                         {"package p\n\n//golyze:ignore  a/b \t why  \nvar x int\n", `a/b@18 "why"`},
		"space after a comma":            {"package p\n\n//golyze:ignore a/b, c/d\nvar x int\n", `a/b@17 "c/d" | a space ends the list of rule IDs, and this one ends with a comma (write a/b,c/d without a space, or remove the comma)`},
		"comma before the reason":        {"package p\n\n//golyze:ignore a/b, why\nvar x int\n", `a/b@17 "why" | a space ends the list of rule IDs, and this one ends with a comma (write a/b,<linter>/<check> without a space, or remove the comma)`},
		"behind another comment":         {"package p\n\nvar x int // note //golyze:ignore a/b why\n", `3:19 "" | this is part of the comment before it (put it on a line of its own above the code, or first in the comment)`},
		"behind //nolint":                {"package p\n\nvar x int //nolint:b //golyze:ignore-file a/b\n", `3:22 "" | this is part of the comment before it (put it on a line of its own above the code, or first in the comment)`},
		"mentioned at the end of a line": {"package p\n\nvar x int // see //golyze:ignore in the docs\n", ""},
		"above a comment without code":   {"package p\n\n//golyze:ignore a/b\n// TODO\n\nvar x int\n", `a/b@17 "" | ` + above + "; only //golyze:ignore-file can suppress a finding on a comment that has no code below it"},
		"file":                           {"//golyze:ignore-file a/b why\npackage p\n", `a/b@22 "why"`},
		"file after a constraint":        {"//go:build linux\n\n//golyze:ignore-file a/b\n\npackage p\n", `a/b@22 ""`},

		"space after the slashes": {"package p\n\n// golyze:ignore a/b\nvar x int\n", `3:1 "" | a space after // makes it an ordinary comment (write //golyze:ignore)`},
		"no rule":                 {"package p\n\n//golyze:ignore\nvar x int\n", `3:1 "" | no rule ID (write //golyze:ignore <linter>/<check>)`},
		"no rule, only a comma":   {"package p\n\n//golyze:ignore , a/b\nvar x int\n", `3:1 "a/b" | no rule ID (write //golyze:ignore <linter>/<check>)`},
		"empty rule":              {"package p\n\n//golyze:ignore a/b,,c/d\nvar x int\n", `a/b@17 "" | empty rule ID in "a/b,,c/d"`},
		"empty last rule":         {"package p\n\n//golyze:ignore a/b,\nvar x int\n", `a/b@17 "" | empty rule ID in "a/b,"`},
		"unknown form":            {"package p\n\n//golyze:ignore-next-line a/b\nvar x int\n", `3:1 "" | unknown form //golyze:ignore-next-line (write //golyze:ignore or //golyze:ignore-file)`},
		"blank line below":        {"package p\n\n//golyze:ignore a/b\n\nvar x int\n", `a/b@17 "" | ` + above},
		"end of a block":          {"package p\n\nfunc f() {\n\t//golyze:ignore a/b\n}\n", `a/b@18 "" | ` + above},
		"end of the file":         {"package p\n\n//golyze:ignore a/b", `a/b@17 "" | ` + above},
		"above package":           {"//golyze:ignore a/b\npackage p\n", `a/b@17 "" | //golyze:ignore above the package clause covers no code (did you mean //golyze:ignore-file?)`},
		"file after package":      {"package p\n\n//golyze:ignore-file a/b\nvar x int\n", `a/b@22 "" | //golyze:ignore-file must come before the package clause`},
		"file on package's line":  {"package p //golyze:ignore-file a/b\n", `a/b@32 "" | //golyze:ignore-file must come before the package clause`},

		"prose":             {"package p\n\n// golyze:ignored things\nvar x int\n", ""},
		"another directive": {"package p\n\n//golyze:other a/b\nvar x int\n", ""},
		"in a sentence":     {"package p\n\n// Write //golyze:ignore a/b.\nvar x int\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, c := range parseSource(t, tc.src) {
				if len(c.Rules) == 0 {
					got = append(got, fmt.Sprintf("%d:%d", c.Pos.Line, c.Pos.Column))
				}
				for _, r := range c.Rules {
					got = append(got, fmt.Sprintf("%s@%d", r.ID, r.Pos.Column))
					if !strings.HasPrefix(tc.src[r.Pos.Offset:], r.ID) {
						t.Errorf("%s is not at the offset %d, where a fix would edit it", r.ID, r.Pos.Offset)
					}
				}
				got = append(got, fmt.Sprintf("%q", c.Reason))
				for _, p := range c.Problems {
					got = append(got, "| "+p)
				}
			}
			if g := strings.Join(got, " "); g != tc.want {
				t.Errorf("got  %s\nwant %s", g, tc.want)
			}
		})
	}
}

func TestInGoMod(t *testing.T) {
	const src = "module example.com/m // see golyze:ignore\r\n" +
		"//golyze:ignore local/r a reason\r\n" +
		"replace example.com/dep => ./dep //golyze:ignore local/r\n" +
		"require example.com/dep v1.0.0 // indirect //golyze:ignore local/r\n" +
		"// golyze:ignore local/r\n"
	var got []string
	for _, c := range InGoMod("go.mod", []byte(src)) {
		got = append(got, fmt.Sprint(c.Pos, " ", strings.Join(c.Problems, "; ")))
	}
	const text = " no comment suppresses a finding in go.mod"
	if want := []string{"go.mod:2:1" + text, "go.mod:3:34" + text, "go.mod:4:44" + text, "go.mod:5:1" + text}; !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
