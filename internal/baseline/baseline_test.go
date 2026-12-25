package baseline

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/escape"
)

func TestEntry(t *testing.T) {
	for want, e := range map[string]Entry{
		"internal/db:(*Client).Close:errcheck/unchecked-error": {Dir: "internal/db", Decl: "(*Client).Close", Rule: "errcheck/unchecked-error"},
		"internal/db [test]:TestOpen:local/no-time-now":        {Dir: "internal/db", Test: true, Decl: "TestOpen", Rule: "local/no-time-now"},
		".:init@a:b.go:staticcheck/SA4006":                     {Dir: ".", Decl: "init@a:b.go", Rule: "staticcheck/SA4006"},
	} {
		if got := e.String(); got != want {
			t.Errorf("%+v is written %q, want %q", e, got, want)
		}
		if got, err := ParseEntry(want); err != nil || got != e {
			t.Errorf("%q is read as %+v, %v", want, got, err)
		}
	}
	for _, s := range []string{"", "a", "a:F", ":F:l/c", "a::l/c", "a:F:l", "a:F:/c", "../a:F:l/c", "/a:F:l/c", "a/:F:l/c", "a//b:F:l/c", " [test]:F:l/c"} {
		if e, err := ParseEntry(s); err == nil {
			t.Errorf("%q is read as %+v, want an error", s, e)
		}
	}
}

func TestDecls(t *testing.T) {
	// Each comment names what the position of its first letter is in.
	const src = `// @a.go
package m

import "os" // @a.go

// F
func F() { // F
	_ = func() { _ = 0 /* F */ }
} // F

// @a.go

func (c *T) M()             { /* (*T).M */ }
func (T) V()                { /* (T).V */ }
func (g *G[K, V]) M()       { /* (*G).M */ }
func (g (G[K, V])) V()      { /* (G).V */ }
func (T) _()                { /* (T)._@a.go */ }
func init()                 { /* init@a.go */ }
func _()                    { /* _@a.go */ }

var /* one */ one, two = 1, /* one */ 2
var _, named = /* named */ os.Pipe()
var _ = /* _@a.go */ 1

// A
const ( // A
	// A
	A = iota // A
	// B
	B
	_ = /* _@a.go */ 1
	// @a.go is wrong here: B's group goes by A
)

type (
	// T
	T struct{ /* T */ }
	G[K, V any] struct {
		k K // G
	}
)
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "dir/a.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	d := DeclsOf(fset, f, "dir/a.go")
	for _, g := range f.Comments {
		for _, c := range g.List {
			want := strings.TrimSpace(strings.Trim(c.Text, "/*"))
			if strings.HasPrefix(want, "@a.go is wrong") {
				want = "A"
			}
			pos := fset.Position(c.Pos())
			if got := d.At(pos.Line, pos.Column); got != want {
				t.Errorf("line %d: %q, want %q", pos.Line, got, want)
			}
		}
	}
	for name, test := range map[string]bool{"package m_test": true, "package m": false} {
		f, err := parser.ParseFile(fset, "a_test.go", name, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := DeclsOf(fset, f, "a_test.go").Test; got != test {
			t.Errorf("%s: test %v, want %v", name, got, test)
		}
	}
}

// tree writes files below .golyze of a new module root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, text := range files {
		path := filepath.Join(root, dirName, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRecordAddsUp(t *testing.T) {
	root := tree(t, map[string]string{
		"baseline/a/snapshot.yaml":   "violations:\n  \"a:F:l/c\": 3\n  \"a [test]:F:l/c\": 1\n",
		"baseline/snapshot.yaml":     "violations:\n  \".:main:l/c\": 1\n",
		"baseline/a/b/snapshot.yaml": "violations:\n  \"a/b:F:l/c\": 1\n",
		"approvals/1.yaml":           "violations:\n  \"a:F:l/c\": 1\n",
		"approvals/2.yaml":           "violations:\n  \"a:F:l/c\": 1\n  \"a/b:F:l/c\": -1\n  \"a/b:G:l/c\": 1\n",
		"approvals/.3.yaml":          "of an editor",
		"approvals/README.md":        "# Approvals",
		"feedback/4.yaml":            "useful: true",
	})
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	entry := func(s string) Entry {
		e, err := ParseEntry(s)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	above := r.Above(Counts{entry("a:F:l/c"): 7, entry("a [test]:F:l/c"): 1, entry("a/b:F:l/c"): 1, entry("a/b:G:l/c"): 1, entry("new:F:l/c"): 2})
	if want := (Counts{entry("a:F:l/c"): 2, entry("a/b:F:l/c"): 1, entry("new:F:l/c"): 2}); !maps.Equal(above, want) {
		t.Errorf("above the record: %v, want %v", above, want)
	}
	path, err := Add(root, above)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if _, entries, _ := strings.Cut(string(data), "violations:\n"); err != nil || entries != "  \"a:F:l/c\": 2\n  \"a/b:F:l/c\": 1\n  \"new:F:l/c\": 2\n" {
		t.Errorf("%s: %s", path, data)
	}
	if r, err = Load(root); err != nil || r.Violations[entry("a:F:l/c")] != 7 || r.Violations[entry("a/b:F:l/c")] != 1 {
		t.Errorf("after recording: %v, %v", r, err)
	}
}

func TestRecordThatCannotBeRead(t *testing.T) {
	for _, tc := range []struct{ file, text, want string }{
		{"approvals/1.yaml", "", "the file is empty"},
		{"approvals/1.yaml", "<<<<<<< HEAD\n", "yaml"},
		{"approvals/1.yaml", "violation:\n  \"a:F:l/c\": 1\n", `field "violation" is unknown to this version of golyze`},
		{"approvals/1.yaml", "violations:\n  \"a:F:l/c\": many\n", "into int"},
		{"approvals/1.yaml", "violations:\n  \"a:F:l/c\": 1\n  \"a:F:l/c\": 1\n", "already defined"},
		{"approvals/1.yaml", "violations:\n  \"a:F:l/c\": -9223372036854775808\n", "at most 1000000"},
		{"approvals/1.yaml", "violations:\n  \"a:F:l/c\": 1000001\n", "at most 1000000"},
		{"approvals/1.yaml", "violations:\n  F: 1\n", `"F" is no entry`},
		{"approvals/1.yaml", "violations: {}\n---\nviolations: {}\n", "more than one"},
		{"approvals/1.yml", "violations: {}\n", "rename it"},
		{"baseline/a/snapshot.yml", "violations: {}\n", "rename it"},
		{"baseline/a/snapshot.yaml", "violations:\n  \"b:F:l/c\": 1\n", `"b:F:l/c" is not of the package a`},
		{"baseline/a/snapshot.yaml", "violations:\n  \"a:F:l/c\": 0\n", "at least 1"},
	} {
		_, err := Load(tree(t, map[string]string{tc.file: tc.text}))
		if err == nil || !strings.Contains(err.Error(), tc.file+": ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s with %q: %v, want %q", tc.file, tc.text, err, tc.want)
		}
	}
	for _, tc := range []struct{ file, text, want string }{
		{"config/summary.yaml", "summaries: {}\n", "config is from an older version of golyze"},
		{"approvals/1.yaml", "violations:\n  \"a:F:l/c\": 1\nsuppressions:\n  \"a:F:l/c\": 1\n", `1.yaml has "suppressions", from an older version of golyze`},
		{"approvals/1.yaml", "config:\n  \"golyze.yaml:l/c\": \"off\"\nat: \"golyze.yaml:3\"\n", `1.yaml has "config", from`},
		{"baseline/a/snapshot.yaml", "suppressions:\n  \"a:F:l/c\": 1\n", `snapshot.yaml has "suppressions", from`},
	} {
		_, err := Load(tree(t, map[string]string{tc.file: tc.text}))
		if _, ok := errors.AsType[*OldError](err); !ok || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "record the violations again") {
			t.Errorf("%s with %q: %v, want %q", tc.file, tc.text, err, tc.want)
		}
	}
	const many = "violations:\n  \"a:F:l/c\": 600000\n"
	if _, err := Load(tree(t, map[string]string{"approvals/1.yaml": many, "approvals/2.yaml": many})); err == nil || !strings.Contains(err.Error(), "the number 1200000 for \"a:F:l/c\"") {
		t.Errorf("too many in two files: %v", err)
	}
	r := loadRecord(t, tree(t, map[string]string{"approvals/1.yaml": many + "  \"a:G:l/c\": 600000\n"}))
	if _, _, err := r.Move(entryOf(t, "a:F:l/c"), entryOf(t, "a:G:l/c")); err == nil || !strings.Contains(err.Error(), "would have the number 1200000") {
		t.Errorf("too many by a move: %v", err)
	}
	for _, tc := range []struct {
		allowed, more int
		want          string
	}{
		{0, most, ""}, {most - 1, 1, ""}, {-most, most, ""},
		{most, 1, "would have the number 1000001, "}, {-most, most + 1, "would have the number 1000001 in the new file"},
	} {
		e := entryOf(t, "a:F:l/c")
		r := loadRecord(t, tree(t, map[string]string{"approvals/1.yaml": fmt.Sprintf("violations:\n  \"a:F:l/c\": %d\n", tc.allowed)}))
		if err := r.Fits(Counts{e: tc.more}); (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%d more than %d: %v, want %q", tc.more, tc.allowed, err, tc.want)
		}
	}
}

// The path of a module is in most errors, and could look like another line.
func TestErrorsEscapeThePath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "m\x1b[31m\ngolyze: forged")
	put := func(name, text string) {
		t.Helper()
		path := filepath.Join(root, dirName, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(text), 0o644)); err != nil {
			t.Skip("no such name on this system:", err)
		}
	}
	check := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), `m\x1b[31m\ngolyze: forged`) || escape.Needed(err.Error()) {
			t.Errorf("%s: %q", what, err)
		}
	}
	all := func(Entry) bool { return false }
	put("approvals/1.yaml", "violations:\n  \"a:F:l/c\": -5\n  \"a:G:l/c\": 1\n")
	_, err := loadRecord(t, root).Compact(Counts{entryOf(t, "a:G:l/c"): 1}, all)
	check("below zero", err)

	put("approvals/1.yaml", "violations:\n  \"a:F:l/c\": 1\n")
	c, err := loadRecord(t, root).Compact(Counts{}, all)
	if err != nil {
		t.Fatal(err)
	}
	put("approvals/1.yaml", "violations:\n  \"a:F:l/c\": 2\n")
	check("changed", c.Write())

	put("approvals/1.yaml", "")
	_, err = Load(root)
	check("empty", err)

	put("approvals/1.yaml", "violations:\n  \"a:F:l/c\": 600000\n")
	put("approvals/2.yaml", "violations:\n  \"a:F:l/c\": 600000\n")
	_, err = Load(root)
	check("too many", err)
}

func TestParseMoved(t *testing.T) {
	for _, s := range []string{"p:F", "p [test]:(*T).M", "p:init@a:b.go", "p:init@a:b.go:govet/printf", "p:F:l/c"} {
		if e, err := ParseMoved(s); err != nil || e.String() != s {
			t.Errorf("%q: %q, %v", s, e, err)
		}
	}
	for _, s := range []string{"F", "p:", ":F", "p:F:errcheck", "p:F\x1b", "../p:F"} {
		if e, err := ParseMoved(s); err == nil {
			t.Errorf("%q: read as %q", s, e)
		}
	}
}
