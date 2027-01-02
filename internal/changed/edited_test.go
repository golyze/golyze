package changed

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestOldLines(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after string
		want          []int
	}{
		"same":              {"a\nb\n", "a\nb\n", []int{1, 2, 3}},
		"edited in place":   {"a\nb\nc\n", "a\nx\nc\n", []int{1, 2, 3, 4}},
		"added":             {"a\nb\n", "a\nx\ny\nb\n", []int{1, 0, 0, 2, 3}},
		"removed":           {"a\nb\nc\n", "a\nc\n", []int{1, 3, 4}},
		"fewer":             {"a\nb\nc\nd\n", "a\nx\nd\n", []int{1, 0, 4, 5}},
		"far from the edit": {"a\n1\n2\n3\n4\n5\n6\nb\n", "x\na\n1\n2\n3\n4\n5\n6\nb\n", []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}},
		"looks like a name": {"-- a\nb\n", "++ x\nb\n", []int{1, 2, 3}},
	} {
		if got := oldLines([]byte(tc.before), []byte(tc.after)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestUnknown(t *testing.T) {
	at := func(file string, line int, text string) report.Issue {
		return report.Issue{Rule: "r/r", Text: text, Pos: token.Position{Filename: file, Line: line}}
	}
	edits := map[string]Edit{"a.go": {[]byte("one\ntwo\nthree\n"), []byte("import\none\nTWO\nthree\n")}}
	known := []report.Issue{at("a.go", 1, "m"), at("a.go", 2, "was"), at("b.go", 7, "m")}
	got := Unknown(edits, []report.Issue{at("a.go", 2, "m"), at("a.go", 3, "is"), at("a.go", 4, "m"), at("b.go", 7, "m")}, known)
	if want := []report.Issue{at("a.go", 4, "m")}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Of two on lines with the same text, the declaration tells which is known.
	in := func(decl string, line int) report.Issue {
		is := at("c.go", line, "m")
		is.Place = report.Place{Decl: decl}
		return is
	}
	edits = map[string]Edit{"c.go": {[]byte("A\nsame\nB\nold\nsame\n"), []byte("A\nsame\nB\nsame\nnew\nnew\n")}}
	got = Unknown(edits, []report.Issue{in("A", 2), in("B", 4)}, []report.Issue{in("B", 5)})
	if want := []report.Issue{in("A", 2)}; !slices.Equal(got, want) {
		t.Errorf("by declaration: got %v, want %v", got, want)
	}
}

// Findings with the same message, often on lines with the same text: which of them is new
// decides what an agent is told to fix.
func TestUnknownAmongEqualFindings(t *testing.T) {
	type files = map[string]string
	f := func(name string, lines ...string) string {
		return "\nfunc " + name + "() {\n\t" + strings.Join(lines, "\n\t") + "\n}\n"
	}
	old := f("F", "a()", "bad(1)", "b()")
	for name, test := range map[string]struct {
		before, after files
		want          string
	}{
		"one of two moved in its function":          {files{"a.go": f("F", "bad(1)", "a()", "bad(1)", "b()", "c()")}, files{"a.go": f("F", "bad(1)", "a()", "b()", "c()", "bad(1)")}, ""},
		"one more above the old one":                {files{"a.go": old}, files{"a.go": f("F", "bad(1)", "a()", "bad(1)", "b()")}, "a.go:4"},
		"one more below the old one":                {files{"a.go": old}, files{"a.go": f("F", "a()", "bad(1)", "b()", "bad(1)")}, "a.go:7"},
		"one more in a function above":              {files{"a.go": old}, files{"a.go": f("G", "bad(1)") + old}, "a.go:4"},
		"another line above the old one that moved": {files{"a.go": old}, files{"a.go": f("F", "bad(2)", "a()", "b()", "bad(1)")}, "a.go:4"},
		"one more in another file, and the old function has another name": {
			files{"b.go": old}, files{"a.go": f("G", "bad(1)"), "b.go": f("H", "a()", "b()", "bad(1)")}, "a.go:4"},
		"the function moved to another file":              {files{"a.go": old, "b.go": ""}, files{"a.go": "", "b.go": old}, ""},
		"the line moved to another function":              {files{"a.go": old + f("G", "c()")}, files{"a.go": f("F", "a()", "b()") + f("G", "c()", "bad(1)")}, ""},
		"one fixed, and another line in another function": {files{"a.go": old + f("G", "c()")}, files{"a.go": f("F", "a()", "b()") + f("G", "c()", "bad(2)")}, "a.go:10"},
		"another rule on an edited line":                  {files{"a.go": old}, files{"a.go": strings.Replace(old, "bad(1)", "worse(1)", 1)}, "a.go:5"},
	} {
		t.Run(name, func(t *testing.T) {
			edits := map[string]Edit{}
			var known, now []report.Issue
			for file, text := range test.after {
				was, is := "package p\n"+test.before[file], "package p\n"+text
				edits[file] = Edit{[]byte(was), []byte(is)}
				known, now = append(known, badInFile(t, file, []byte(was))...), append(now, badInFile(t, file, []byte(is))...)
			}
			slices.SortFunc(now, func(a, b report.Issue) int { return strings.Compare(a.Pos.Filename, b.Pos.Filename) })
			var got []string
			for _, is := range Unknown(edits, now, known) {
				got = append(got, fmt.Sprintf("%s:%d", is.Pos.Filename, is.Pos.Line))
			}
			if got := strings.Join(got, ", "); got != test.want {
				t.Errorf("new: %q, want %q", got, test.want)
			}
		})
	}
}
