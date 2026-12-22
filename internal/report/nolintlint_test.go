package report

import (
	"go/token"
	"os"
	"path/filepath"
	"testing"
)

// Without //nolint, nothing tells whether a directive is used, so none is
// reported as unused.
func TestNolintNotHonored(t *testing.T) {
	pos := token.Position{Filename: "a.go", Line: 1, Column: 1}
	p := &Processor{Generated: GeneratedOff}
	got := p.Process([]Issue{
		{Linter: NolintLinter, Pos: pos, ExpectNoLint: true, ExpectedLinter: "errcheck"},
		{Linter: NolintLinter, Pos: pos, Text: "kept"},
	})
	if len(got) != 1 || got[0].Text != "kept" {
		t.Errorf("got %+v", got)
	}
}

func TestUnusedNolintCandidates(t *testing.T) {
	src := "package p\n\nfunc f() {\n\tg() //nolint:errcheck\n\tg() //nolint:errcheck\n\tg() //nolint:govet\n\tg() //nolint\n}\n"
	file := filepath.Join(t.TempDir(), "p.go")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	at := func(line int) token.Position { return token.Position{Filename: file, Line: line, Column: 1} }
	cand := func(line int, linter string) Issue {
		return Issue{Linter: NolintLinter, Pos: at(line), ExpectNoLint: true, ExpectedLinter: linter}
	}
	p := &Processor{Generated: GeneratedOff, Nolint: true, Enabled: func(l string) bool { return l == "errcheck" || l == "nolintlint" }}
	got := p.Filter([]Issue{
		{Linter: "errcheck", Pos: at(4)},
		cand(4, "errcheck"), // used
		cand(5, "errcheck"), // unused
		cand(6, "govet"),    // linter does not run
		cand(7, ""),         // bare, nothing suppressed
	})
	var lines []int
	for _, is := range got {
		lines = append(lines, is.Pos.Line)
	}
	if len(lines) != 2 || lines[0] != 5 || lines[1] != 7 {
		t.Fatalf("kept lines %v, want [5 7]", lines)
	}
}
