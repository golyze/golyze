package changed

import (
	"go/token"
	"slices"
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
