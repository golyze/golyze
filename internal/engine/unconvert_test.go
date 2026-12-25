package engine

import (
	"slices"
	"strings"
	"testing"
)

// unconvert gives a conversion only by file, line and column. Those that //line
// directives assign can fit several places, another one, or another file.
func TestUnconvertFollowsLineDirectives(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: { unconvert/unnecessary-conversion: error }\n",
		"cgo.go": `package m

// int one(void) { return 1; }
import "C"

func C_(n int) int {
	_ = C.one()
	return int(n)
}
`,
		"lines.go": `package m

//line lines.go:4
func A(n int) int {
	_ = "not a conversion"
	return int(n)
}
`,
		"other.go": `package m

//line plain.go:3
func B(n int) int { return int(n) }
`,
		"plain.go": `package m

func P(n int) int {
	n++
	return n
}
`,
		"ragel.go": `package m

func R(n int) {
//line r.rl:10
	_ = int(n)
//line r.rl:10
	_ = int(n)
}
`,
	})
	want := []string{
		"cgo.go:8:12 unconvert/unnecessary-conversion unnecessary conversion",
		"lines.go:6:0 unconvert/unnecessary-conversion unnecessary conversion",
		"plain.go:3:0 unconvert/unnecessary-conversion unnecessary conversion",
		"ragel.go:5:9 unconvert/unnecessary-conversion unnecessary conversion",
		"ragel.go:7:9 unconvert/unnecessary-conversion unnecessary conversion",
	}
	got, _ := lintTree(t, dir, "")
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
