package migrate

import (
	"math/rand/v2"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestGlobsAgainstExpressions translates random expressions with random files
// and compares the two on other random paths: the globs never select a file
// the expression does not, which would hide its issues, and are the same as an
// expression that has to be exact.
func TestGlobsAgainstExpressions(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pick := func(from ...string) string { return from[r.IntN(len(from))] }
	randomPath := func() string {
		var segs []string
		for range r.IntN(3) {
			segs = append(segs, pick("a", "b", "ab", "ba", "a-b", "a.b", "aab"))
		}
		return path.Join(append(segs, pick("a", "b", "ab", "a_test", "ab.pb", "aXb")+".go")...)
	}
	randomExpr := func() string {
		var b strings.Builder
		b.WriteString(pick("", "", "^", "(^|/)"))
		for range 1 + r.IntN(4) {
			b.WriteString(pick("a", "b", "ab", "/", ".", ".*", ".+", "a?", "[ab]", "(a|b/)", `\.`, "[^/]+", "[^/]*", `_test`, "(a/)?"))
		}
		b.WriteString(pick("", "", "$", "/", `\.go`, `\.go$`, `.go$`))
		return b.String()
	}
	const rounds = 20000
	translated, matched := 0, 0
	for range rounds {
		g := &pathGlobs{above: "."}
		for range r.IntN(6) {
			p := randomPath()
			g.files = append(g.files, goFile{path: p, base: p, out: p})
		}
		expr, exact := randomExpr(), r.IntN(2) == 0
		s, ok, err := g.translate(expr, exact)
		if err != nil {
			t.Fatalf("%q: %v", expr, err)
		}
		if !ok {
			continue
		}
		translated++
		re := regexp.MustCompile(expr)
		globs, err := config.CompileGlobs(s.globs)
		if err != nil {
			t.Fatalf("%q: %v", expr, err)
		}
		for i := range 40 {
			p := randomPath()
			if i < len(g.files) {
				p = g.files[i].out
			}
			want, got := re.MatchString(p), config.MatchAny(globs, p)
			if want {
				matched++
			}
			if s.never && want || s.everyGo && !want {
				t.Errorf("%q: never %v, everyGo %v, but on %s it is %v", expr, s.never, s.everyGo, p, want)
			}
			if got && !want || want && !got && (exact || i < len(g.files)) {
				t.Errorf("%q (exact %v, files %v): %q on %s is %v, want %v", expr, exact, g.files, s.globs, p, got, want)
			}
		}
		if t.Failed() {
			return
		}
	}
	if translated < rounds/2 || matched < rounds {
		t.Errorf("only %d of %d expressions had globs, and %d paths matched", translated, rounds, matched)
	}
}

// TestGlobsRelativeToGolyzeYAML compares the globs of expressions that start
// at golangci-lint's directory, above, below and beside golyze.yaml's.
func TestGlobsRelativeToGolyzeYAML(t *testing.T) {
	for _, tc := range []struct {
		below, above, expr string
		want               []string
	}{
		{"sub", "..", `^sub/a/`, []string{"a/**"}},
		{"sub", "..", `^sub/`, []string{"**"}},
		{"sub", "..", `^other/`, nil},
		{"sub", "..", `/a/`, []string{"*/**/a/**"}},
		{"..", "conf", `^\.\./a/`, []string{"a/**"}},
		{"..", "conf", `^a/`, []string{"conf/a/**"}},
	} {
		g := &pathGlobs{below: tc.below, above: tc.above}
		s, ok, err := g.translate(tc.expr, false)
		if err != nil || !ok || !slices.Equal(s.globs, tc.want) {
			t.Errorf("golyze.yaml in %q, %q: %q, %v, %v, want %q", tc.below, tc.expr, s.globs, ok, err, tc.want)
		}
	}
}

func TestWithin(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"internal/legacy/**", "internal/**", true},
		{"internal/**", "internal/legacy/**", false},
		{"internal2/**", "internal/**", false},
		{"internal/a.go", "**", true},
		{"internal/a_test.go", "**/*_test.go", true},
		{"a_test.go", "**/*_test.go", true},
		{"internal/**/*_test.go", "**/*_test.go", true},
		{"internal/**", "**/*_test.go", false},
		{"cmd/x/main.go", "**/main.go", true},
		{"main.go", "**/main.go", true},
		{"cmd/domain.go", "**/main.go", false},
		{"x/pkg/a/**", "**/pkg/**", false}, // it is, but this is not found out
		{"internal/**", "internal/** !internal/a/**", false},
		{"internal/** !internal/a/**", "internal/** !internal/a/**", true},
	} {
		if got := within(strings.Fields(tc.a), strings.Fields(tc.b)); got != tc.want {
			t.Errorf("within(%s, %s) = %v", tc.a, tc.b, got)
		}
	}
}
