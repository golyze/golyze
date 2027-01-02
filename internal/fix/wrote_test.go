package fix

import (
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestWrote(t *testing.T) {
	const src = "package p\n\nfunc F() {\n\ta == b\n\tc == d\n\tkept()\n\te; f\n\tg(u, v, w)\n}\n"
	at := func(from, to, text string) report.Edit {
		start := strings.Index(src, from)
		return report.Edit{File: "a.go", Of: report.IDOf([]byte(src)), Start: start, End: start + len(to), Text: text}
	}
	fixes := []*report.Fix{
		{Edits: []report.Edit{at("a ==", "", "is("), at(" == b", " == ", ", "), at("\n\tc", "", ")")}},
		{Edits: []report.Edit{at("c == d", "c == d", "if  isnt(c, d) {\n}")}},
		{Edits: []report.Edit{at("e;", "e", "one()")}},
		{Edits: []report.Edit{at("f\n", "f", "two()")}},
		{Edits: []report.Edit{at("v, w", "v", "three")}},
	}
	pass, err := Make(func(string) ([]byte, error) { return []byte(src), nil }, fixes)
	if err != nil {
		t.Fatal(err)
	}
	after := string(pass.Files[0].After)
	for text, want := range map[string]int{
		"is(a": 0, "a, b": 0, "b)": 0, "isnt": 1, "d) {": 1, "one": 2, "two": 3,
		"kept": -1, "func": -1, "}\n\tkept": 1,
		"g(u": -1, "u, three": -1, "three": 4, "w)": -1, // one edit is around nothing
	} {
		i := strings.Index(after, text)
		if i < 0 {
			t.Fatalf("no %q in\n%s", text, after)
		}
		if got, ok := pass.Wrote("a.go", i); ok != (want >= 0) || ok && got != want {
			t.Errorf("%q: fix %d, %v, want %d", text, got, ok, want)
		}
	}
	if _, ok := pass.Wrote("b.go", 0); ok {
		t.Error("a file without a fix has one")
	}
}
