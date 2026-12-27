package cli

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// A finding is named after the Go file that a //line directive assigns, which
// need not be a file of the package.
func TestFindingBelowALineDirective(t *testing.T) {
	const body = "import \"errors\"\n\nfunc F() {\n%s\terrors.New(\"x\")\n}\n"
	place := regexp.MustCompile(`(?m)^(\S+?): .*\(govet/unusedresult\)$`)
	for _, tt := range []struct{ name, above, inside, want string }{
		{"a Go file that is not there", "", "//line other.go:20\n", "other.go:20:0"},
		// q.go is longer than the offset of the call.
		{"another file of the package", "", "//line q.go:2\n", "q.go:2:0"},
		{"its own name", "", "//line p.go:20\n", "p.go:20:0"},
		{"a file other than Go", "", "//line g.y:20\n", "p.go:7:2"},
		{"a Go file under a directive above the package clause", "//line g.y:1\n", "//line other.go:30\n", "other.go:30:0"},
		{"a file other than Go above the package clause", "//line g.y:1\n", "", "p.go:7:2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":       goMod,
				".golyze.yaml": "rules:\n  govet/unusedresult: error\n",
				"p.go":         tt.above + "package p\n\n" + fmt.Sprintf(body, tt.inside),
				"q.go":         "package p\n\n// " + strings.Repeat("padding ", 20) + "\nfunc Q() {}\n",
			})
			code, stdout, stderr := run("run", "--no-cache")
			var got []string
			for _, m := range place.FindAllStringSubmatch(stdout, -1) {
				got = append(got, m[1])
			}
			if code != 1 || strings.Join(got, ", ") != tt.want {
				t.Errorf("exit %d, got %q, want %q\n%s%s", code, got, tt.want, stdout, stderr)
			}
		})
	}
}
