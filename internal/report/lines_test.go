package report

import (
	"bytes"
	"go/token"
	"strings"
	"testing"
)

// TestOneLinePerIssue checks that names, messages and hints stay in the lines
// of their issue.
func TestOneLinePerIssue(t *testing.T) {
	rel := func(p string) string { return strings.TrimPrefix(p, "/m/") }
	pos := token.Position{Filename: "/m/a.go", Line: 2, Column: 3}
	issues := []Issue{
		{Linter: "staticcheck", Rule: "staticcheck/SA4016", Text: "x &\n\t0 always equals 0", Pos: pos},
		{Linter: "local", Rule: "local/r", Text: "one\r\ntwo\x1b[2J", Hint: "do this:\n  f(\u202ex)\n", Pos: pos},
		{Linter: "local", Rule: "local/a\nb", Text: "m", Pos: token.Position{Filename: "/m/a\nb.go", Line: 1, Column: 1}},
		{Linter: "golyze", Rule: "golyze/new-suppression", Text: "m", Hint: "ask\nrun: x", Pos: pos},
	}
	for name, tc := range map[string]struct {
		write func(*bytes.Buffer)
		want  string
	}{
		"agent": {
			func(b *bytes.Buffer) { WriteAgent(b, issues, rel, 0) },
			`a.go:2:3: staticcheck/SA4016: x & 0 always equals 0
a.go:2:3: local/r: one two\x1b[2J (hint: do this: f(\u202ex))
a\nb.go:1:1: local/a\nb: m
a.go:2:3: golyze/new-suppression: m; next: ask run: x
`,
		},
		"text": {
			func(b *bytes.Buffer) { WriteText(b, issues, rel) },
			`a.go:2:3: x & 0 always equals 0 (staticcheck/SA4016)
a.go:2:3: one two\x1b[2J (local/r)
	hint: do this:
	        f(\u202ex)
a\nb.go:1:1: m (local/a\nb)
a.go:2:3: m (golyze/new-suppression)
	next: ask
	      run: x
`,
		},
		"fixed, agent": {
			func(b *bytes.Buffer) { WriteFixedAgent(b, issues[:3], rel, 0) },
			`a.go:2:3: fixed: staticcheck/SA4016: x & 0 always equals 0
a.go:2:3: fixed: local/r: one two\x1b[2J
a\nb.go:1:1: fixed: local/a\nb: m
`,
		},
		"fixed, text": {
			func(b *bytes.Buffer) { WriteFixedText(b, issues[:3], rel) },
			`a.go:2:3: fixed: x & 0 always equals 0 (staticcheck/SA4016)
a.go:2:3: fixed: one two\x1b[2J (local/r)
a\nb.go:1:1: fixed: m (local/a\nb)
`,
		},
	} {
		var b bytes.Buffer
		tc.write(&b)
		if got := b.String(); got != tc.want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, tc.want)
		}
	}
}
