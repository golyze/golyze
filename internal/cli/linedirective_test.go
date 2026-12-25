package cli

import (
	"regexp"
	"strings"
	"testing"
)

// godox and nestif get the lines of the code they report from libraries that
// follow //line directives, which can name lines that the file does not have.
func TestCommentAndIfBelowALineDirective(t *testing.T) {
	const body = `func F(a, b, c, d bool) {
	// TODO: later
	if a {
		if b {
			if c {
				if d {
				}
			}
		}
	}
}
`
	place := regexp.MustCompile(`(?m)^(\S+?): .*\(((?:godox|nestif)/[a-z-]+)\)$`)
	for _, tt := range []struct{ name, above, want string }{
		{"beyond the end of the file", "package p\n\n//line p.y:100\n",
			"p.go:5:3 godox/todo-comment, p.go:6:1 nestif/nested-if"},
		{"within the file", "package p\n\n//line p.y:1\n",
			"p.go:5:3 godox/todo-comment, p.go:6:1 nestif/nested-if"},
		{"above the package clause", "//line p.y:100\npackage p\n\n",
			"p.go:5:3 godox/todo-comment, p.go:6:1 nestif/nested-if"},
		// A directive that names a Go file places findings there, as for
		// every linter.
		{"a Go file", "package p\n\n//line q.go:100\n",
			"q.go:101:0 godox/todo-comment, q.go:102:0 nestif/nested-if"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":      goMod,
				"golyze.yaml": "rules:\n  godox/todo-comment: error\n  nestif/nested-if: error\n",
				"p.go":        tt.above + body,
			})
			code, stdout, stderr := run("run", "--no-cache")
			var got []string
			for _, m := range place.FindAllStringSubmatch(stdout, -1) {
				got = append(got, m[1]+" "+m[2])
			}
			if code != 1 || strings.Join(got, ", ") != tt.want {
				t.Errorf("exit %d, got %q, want %q\n%s%s", code, got, tt.want, stdout, stderr)
			}
		})
	}
}
