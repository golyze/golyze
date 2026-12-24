package linters

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tetafro/godot"
	"golang.org/x/tools/go/analysis"
)

func TestGodotCommentLines(t *testing.T) {
	long := strings.Repeat("a\n", 20)
	for _, tc := range []struct {
		name, src string
		want      []int
	}{
		{"two on a line", "/* A=0, */ /* five bits */\nconst B = 5\n", []int{3}},
		{"two on a line with a period", "/* A=0, */ /* five bits. */\nconst B = 5\n", nil},
		{"three on a line", "/* a. */ /* b. */ /* c */\nconst B = 5\n", []int{3}},
		{"directive after a comment", "/* a */ //nolint:all\nconst B = 5\n", nil},
		{"after a comment of two lines", "/* a\nb. */ /* c */\nconst B = 5\n", []int{4}},
		{"before a comment of two lines", "/* a. */ /* b\nc */\nconst B = 5\n", []int{4}},
		{"between other lines", "// a.\n/* b\nc */ /* d */\n// e\nconst B = 5\n", []int{6}},
		{"in a block", "const (\n\t/* a. */ /* b */\n\tB = 5\n)\n", []int{4}},
		{"the next comment", "/* a. */ /* b. */\nconst B = 5\n\n// c\nconst C = 5\n", []int{6}},
		{"carriage returns", strings.ReplaceAll("/*\n"+long+"b */\nconst B = 5\n", "\n", "\r\n"), []int{24}},
		{"carriage returns, end on its own line", strings.ReplaceAll("/*\n"+long+"b\n*/\nconst B = 5\n", "\n", "\r\n"), []int{24}},
		{"carriage returns with a period", strings.ReplaceAll("/*\n"+long+"b.\n*/\nconst B = 5\n", "\n", "\r\n"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := godotLines(t, "package p\n\n"+tc.src); !slices.Equal(got, tc.want) {
				t.Errorf("findings in lines %v, want %v", got, tc.want)
			}
		})
	}
}

// TestGodotArrangements runs godot on random arrangements of comments.
func TestGodotArrangements(t *testing.T) {
	saved := godotSettings
	defer func() { godotSettings = saved }()
	r := rand.New(rand.NewPCG(1, 2))
	comments := []string{"/* a */", "/* B. */", "/**/", "/* a\nb */", "/*\nA.\n*/", "// a\n", "// B.\n", "//nolint:x\n", "/* a.\n\n\n\n\n\n\n\nb */"}
	for range 3000 {
		var src strings.Builder
		src.WriteString("package p\n\n")
		for range 1 + r.IntN(4) {
			src.WriteString(comments[r.IntN(len(comments))])
			src.WriteString([]string{"", " ", "\n"}[r.IntN(3)])
		}
		src.WriteString("\nconst B = 5\n")
		text := src.String()
		if r.IntN(2) == 0 {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		godotSettings.Capital = r.IntN(2) == 0
		godotSettings.Scope = []godot.Scope{godot.DeclScope, godot.TopLevelScope, godot.NoInlineScope, godot.AllScope}[r.IntN(4)]
		func() {
			defer func() {
				if p := recover(); p != nil {
					t.Errorf("%v with %+v on %q", p, godotSettings, text)
				}
			}()
			godotLines(t, text)
		}()
	}
}

// godotLines returns the lines in which the rule reports something, and checks
// that it leaves the syntax tree alone.
func godotLines(t *testing.T, src string) []int {
	t.Helper()
	name := filepath.Join(t.TempDir(), "p.go")
	if err := os.WriteFile(name, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	comments := func() string {
		var s strings.Builder
		for _, g := range f.Comments {
			for _, c := range g.List {
				fmt.Fprintf(&s, "%d %q\n", c.Slash, c.Text)
			}
		}
		return s.String()
	}
	before := comments()
	var lines []int
	pass := &analysis.Pass{Fset: fset, Files: []*ast.File{f}, Report: func(d analysis.Diagnostic) {
		lines = append(lines, fset.PositionFor(d.Pos, false).Line)
	}}
	if _, err := godotAnalyzer.Run(pass); err != nil {
		t.Fatal(err)
	}
	if after := comments(); after != before {
		t.Errorf("the comments are now\n%swere\n%s", after, before)
	}
	return lines
}
