package cli

import (
	"fmt"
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

// errcheck names a finding after the file that a //line directive assigns,
// which need not be a file of the package.
func TestErrcheckBelowALineDirective(t *testing.T) {
	const body = "import \"os\"\n\nfunc F() {\n%s\tos.Remove(\"x\")\n}\n"
	place := regexp.MustCompile(`(?m)^(\S+?): .*\(errcheck/unchecked-error\)$`)
	for _, tt := range []struct{ name, above, inside, want string }{
		{"a Go file that is not there", "", "//line other.go:20\n", "other.go:20:0"},
		// q.go is longer than the offset of the call.
		{"another file of the package", "", "//line q.go:2\n", "q.go:2:0"},
		{"its own name", "", "//line p.go:20\n", "p.go:20:0"},
		{"a file other than Go", "", "//line g.y:20\n", ""},
		{"a Go file under a directive above the package clause", "//line g.y:1\n", "//line other.go:30\n", "other.go:30:0"},
		{"a file other than Go above the package clause", "//line g.y:1\n", "", "p.go:7:11"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":      goMod,
				"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n",
				"p.go":        tt.above + "package p\n\n" + fmt.Sprintf(body, tt.inside),
				"q.go":        "package p\n\n// " + strings.Repeat("padding ", 20) + "\nfunc Q() {}\n",
			})
			code, stdout, stderr := run("run", "--no-cache")
			var got []string
			for _, m := range place.FindAllStringSubmatch(stdout, -1) {
				got = append(got, m[1])
			}
			wantCode := 1
			if tt.want == "" {
				wantCode = 0
			}
			if code != wantCode || strings.Join(got, ", ") != tt.want {
				t.Errorf("exit %d, got %q, want %q\n%s%s", code, got, tt.want, stdout, stderr)
			}
		})
	}
}
