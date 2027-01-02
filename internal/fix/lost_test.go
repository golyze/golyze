package fix

import (
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestLost(t *testing.T) {
	const src = "package p\n\nfunc F() {\n\ta() // one\n\t/* two */\n\t//three\n\tb(\"// text\")\n}\n"
	edit := func(from, to, text string) report.Edit {
		start := strings.Index(src, from)
		return report.Edit{File: "a.go", Start: start, End: start + strings.Index(src[start:], to) + len(to), Text: text}
	}
	const lines = "package p\r\n\r\n/* one\r\ntwo\r\n*/\r\nvar x int\r\n"
	if got, want := (&source{src: []byte(lines)}).lost([]report.Edit{{Start: 13, End: len(lines)}}), []string{"/* one\r\ntwo\r\n*/"}; !slices.Equal(got, want) {
		t.Errorf("with CRLF: %q, want %q", got, want)
	}
	for name, tc := range map[string]struct {
		edits []report.Edit
		want  []string
	}{
		"with the code":       {[]report.Edit{edit("a()", "two */", "c()")}, []string{"// one", "/* two */"}},
		"kept":                {[]report.Edit{edit("a()", "two */", "c() // one")}, []string{"/* two */"}},
		"moved":               {[]report.Edit{edit("a()", "one", "c()"), edit("//three", "\n", "// one\n//three\n")}, nil},
		"by itself":           {[]report.Edit{edit("//three", "\n", "")}, []string{"//three"}},
		"other words":         {[]report.Edit{edit("//three", "three", "// Three.")}, nil},
		"within a comment":    {[]report.Edit{edit("three", "three", "four")}, nil},
		"text like a comment": {[]report.Edit{edit("b(", ")", "c()")}, nil},
	} {
		s := &source{src: []byte(src)}
		if got := s.lost(tc.edits); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
