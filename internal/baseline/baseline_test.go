package baseline

import (
	"errors"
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
		"internal/db:(*Client).Close@a:b@c.go:local/x":         {Dir: "internal/db", Decl: "(*Client).Close", File: "a:b@c.go", Rule: "local/x"},
		".:@a.go:local/x":                  {Dir: ".", Decl: "@a.go", Rule: "local/x"},
		".:(T)._@a.go:local/x":             {Dir: ".", Decl: "(T)._@a.go", Rule: "local/x"},
		".:init@a:b.go:staticcheck/SA4006": {Dir: ".", Decl: "init@a:b.go", Rule: "staticcheck/SA4006"},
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

import ( // @a.go
	"os" // @a.go
)

//line gen.y:1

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
	B // B
	C, D = 1, 2 // C
	_ = /* _@a.go */ 1 // _@a.go
	// @a.go is wrong here: B's group goes by A
) // A

type (
	// T
	T struct{ /* T */ }
	// G
	G[K, V any] struct {
		k K // G
	} // G
)

var x = 1; var ( /* y */ y = 1 )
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
			if strings.HasPrefix(c.Text, "//line ") {
				want = "@a.go"
			}
			pos := fset.PositionFor(c.Pos(), false)
			if got := d.At(pos.Line, pos.Column); got != want {
				t.Errorf("line %d: %q, want %q", pos.Line, got, want)
			}
			if from, to, ok := d.Lines(want, 99); !ok || pos.Line < from || pos.Line > to {
				t.Errorf("line %d is not in %d to %d, those of %q", pos.Line, from, to, want)
			}
		}
	}
	if from, to, ok := d.Lines("Gone", 99); ok {
		t.Errorf("a declaration that is not there has the lines %d to %d", from, to)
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

// tree writes files, and directories with a slash at the end, below .golyze of a new
// module root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		path := filepath.Join(root, dirName, name)
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestRecord(t *testing.T) {
	written := map[string]string{
		"baseline/l/c.yaml":         "# legacy\n\"a:F\": 3\n\"a [test]:F\": 1\n\"a:init@x:y.go\": 1\n",
		"baseline/l/deep/er.yaml":   "\".:main\": 1\n",
		"baseline/l/none.yaml":      "{}\n",
		"baseline/l/.c.yaml.new":    "of an update that was interrupted",
		"baseline/l/.editor.yaml":   "of an editor",
		"baseline/README.md":        "# The record",
		"feedback/4.yaml":           "useful: true",
		"baseline/l/removed_later/": "",
	}
	root := tree(t, written)
	r := loadRecord(t, root)
	c, main := "l/c", entryOf(t, ".:main:l/deep/er")
	f := Entry{Dir: "a", Decl: "F", Rule: c}
	if want := (Counts{f: 3, {Dir: "a", Test: true, Decl: "F", Rule: c}: 1, {Dir: "a", Decl: "init@x:y.go", Rule: c}: 1, main: 1}); !maps.Equal(r.Violations, want) {
		t.Errorf("read %v, want %v", r.Violations, want)
	}
	above := r.Above(Counts{f: 5, main: 1, entryOf(t, "new:F:l/c"): 2})
	if want := (Counts{f: 2, entryOf(t, "new:F:l/c"): 2}); !maps.Equal(above, want) {
		t.Errorf("above the record: %v, want %v", above, want)
	}
	if got, want := r.Violations.Totals(), map[string]int{"l/c": 5, "l/deep/er": 1}; !maps.Equal(got, want) {
		t.Errorf("totals %v, want %v", got, want)
	}

	// git has the same files in a commit.
	files := map[string][]byte{}
	for name, text := range written {
		if name, ok := strings.CutPrefix(name, "baseline/"); ok && !strings.HasSuffix(name, "/") {
			files[name] = []byte(text)
		}
	}
	if at, err := At(root, files); err != nil || !maps.Equal(at.Violations, r.Violations) {
		t.Errorf("from a commit: %v, %v", at, err)
	}
}

func TestUpdate(t *testing.T) {
	const kept = "# by hand\n'a:F': 1\n"
	root := tree(t, map[string]string{"baseline/l/c.yaml": "\"b:G\": 1\n", "baseline/l/kept.yaml": kept, "baseline/x/gone.yaml": "\"a:F\": 1\n", "baseline/l/none.yaml": "{}\n"})
	want := Counts{entryOf(t, "a:F:l/kept"): 1, entryOf(t, "a [test]:F:l/c"): 1, entryOf(t, "a:G:l/c"): 2, entryOf(t, "a:F:l/c"): 3, entryOf(t, ".:H:new/one"): 1, entryOf(t, "a:Z:l/c"): 0}
	u, err := loadRecord(t, root).With(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(u); err != nil {
		t.Fatal(err)
	}
	after := map[string]string{"baseline/l/c.yaml": "\"a:F\": 3\n\"a:G\": 2\n\"a [test]:F\": 1\n", "baseline/l/kept.yaml": kept, "baseline/new/one.yaml": "\".:H\": 1\n"}
	if got := filesIn(t, root); !maps.Equal(got, after) {
		t.Errorf("wrote %q, want %q", got, after)
	}
	if _, err := os.Stat(filepath.Join(Path(root), "x")); err == nil {
		t.Error("an empty directory is left")
	}
	delete(want, entryOf(t, "a:Z:l/c"))
	r := loadRecord(t, root)
	if !maps.Equal(r.Violations, want) {
		t.Errorf("read %v, want %v", r.Violations, want)
	}
	if u, err := r.With(want); err != nil || u.Changes() {
		t.Errorf("the same numbers: %v, %v", u, err)
	}
	for want, c := range map[string]Counts{
		"at most 1000000":        {entryOf(t, "a:F:l/c"): most + 1},
		"no entry":               {{Dir: "a", Decl: "F"}: 1},
		"below the module root":  {{Dir: "../a", Decl: "F", Rule: "l/c"}: 1},
		"that cannot be printed": {{Dir: "a", Decl: "F\x1b", Rule: "l/c"}: 1},
	} {
		if _, err := r.With(c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", c, err, want)
		}
	}
}

// An update that fails leaves the files as they were.
func TestUpdateWritesAllOrNothing(t *testing.T) {
	const old = "\"a:F\": 1\n"
	three := map[string]string{"baseline/l/a.yaml": old, "baseline/l/b.yaml": old, "baseline/l/c.yaml": old}
	numbers := Counts{entryOf(t, "a:F:l/a"): 2, entryOf(t, "a:F:l/new"): 1}
	for name, tc := range map[string]struct {
		spoil func(root string) error
		want  string
	}{
		"a file that changed": {func(root string) error {
			return os.WriteFile(filepath.Join(Path(root), "l", "c.yaml"), []byte("\"a:F\": 2\n"), 0o644)
		}, "changed while golyze ran"},
		"a file that is new": {func(root string) error {
			return os.WriteFile(filepath.Join(Path(root), "l", "new.yaml"), []byte(old), 0o644)
		}, "exists already"},
		"a file that is gone": {func(root string) error { return os.Remove(filepath.Join(Path(root), "l", "b.yaml")) }, "b.yaml"},
		"a directory in the way": {func(root string) error {
			return os.MkdirAll(filepath.Join(Path(root), "l", "new.yaml", "x"), 0o755)
		}, "exists already"},
	} {
		t.Run(name, func(t *testing.T) {
			root := tree(t, three)
			u, err := loadRecord(t, root).With(numbers)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.spoil(root); err != nil {
				t.Fatal(err)
			}
			before := filesIn(t, root)
			if err := Write(u); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v, want %q", err, tc.want)
			}
			if got := filesIn(t, root); !maps.Equal(got, before) {
				t.Errorf("the files are %q, want %q", got, before)
			}
		})
	}
	// git can check the files out so that nobody can write them.
	root := tree(t, map[string]string{"baseline/l/a.yaml": old, "baseline/l/b.yaml": old})
	for _, name := range []string{"a.yaml", "b.yaml"} {
		if err := os.Chmod(filepath.Join(Path(root), "l", name), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	u, err := loadRecord(t, root).With(Counts{entryOf(t, "a:F:l/a"): 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := Write(u); err != nil {
		t.Error(err)
	}
	if got, want := filesIn(t, root), map[string]string{"baseline/l/a.yaml": "\"a:F\": 2\n"}; !maps.Equal(got, want) {
		t.Errorf("the files are %q, want %q", got, want)
	}
}

// filesIn returns the files below .golyze.
func filesIn(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	top := filepath.Join(root, dirName)
	if err := filepath.WalkDir(top, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		name, _ := filepath.Rel(top, path)
		out[filepath.ToSlash(name)] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRecordThatCannotBeRead(t *testing.T) {
	for _, tc := range []struct{ file, text, want string }{
		{"l/c.yaml", "", "the file is empty"},
		{"l/c.yaml", "\"a:F\": [\n", "did not find expected"},
		{"l/c.yaml", "- a\n", "cannot unmarshal"},
		{"govet/printf.yaml", "\"a:F\": 1\n<<<<<<< HEAD\n\"a:G\": 1\n=======\n>>>>>>> x\n", "conflict of a merge: run golyze baseline update in its module without paths or --rules, which resolves it"},
		{"local/gone.yaml", "<<<<<<< HEAD\n\"a:G\": 1\n=======\n>>>>>>> x\n", "conflict of a merge: run golyze baseline update in its module without paths or --rules, which resolves it"},
		{"l/c.yaml", "<<<<<<< HEAD\n\"a:G\": 1\n=======\n>>>>>>> x\n", "conflict of a merge, and this golyze has no such rule: use a version that has it, or"},
		{"c.yaml", "<<<<<<< HEAD\n\"a:G\": 1\n=======\n>>>>>>> x\n", "the name is no rule ID"},
		{"l/c.yaml", "\"a:F\": many\n", "into int"},
		{"l/c.yaml", "\"a:F\": \"\\e[31m\"\n", `\x1b[31m`},
		{"l/c.yaml", "\"a:F\": 1\n\"a:F\": 1\n", "already defined"},
		{"l/c.yaml", "\"a:F\": 0\n", "from 1 to 1000000"},
		{"l/c.yaml", "\"a:F\": -9223372036854775808\n", "from 1 to 1000000"},
		{"l/c.yaml", "\"a:F\": 1000001\n", "from 1 to 1000000"},
		{"l/c.yaml", "F: 1\n", `"F" is no entry`},
		{"l/c.yaml", "\"a:\": 1\n", "names no declaration"},
		{"l/c.yaml", "\"../a:F\": 1\n", "below the module root"},
		{"l/c.yaml", "\"a:F@../../x/b.go\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:F@b/c.go\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:F@..\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:init@../b.go\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:@../../x/b.s\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:@/b.s\": 1\n", "has a path after @"},
		{"l/c.yaml", "\"a:F\": 1\n---\n\"a:F\": 1\n", "more than one"},
		{"l/c.yaml", "<<: {\"a:F\": 1}\n{}: 1\n", "line 2: a mapping or a list cannot be a key"},
		{"l/c.yml", "\"a:F\": 1\n", "rename it"},
		{"c.yaml", "\"a:F\": 1\n", "the name is no rule ID"},
	} {
		_, err := Load(tree(t, map[string]string{"baseline/" + tc.file: tc.text}))
		if err == nil || !strings.Contains(filepath.ToSlash(err.Error()), tc.file+": ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s with %q: %v, want %q", tc.file, tc.text, err, tc.want)
		}
	}
	for file, text := range map[string]string{
		"config/summary.yaml":        "summaries: {}\n",
		"approvals/1.yaml":           "violations:\n  \"a:F:l/c\": 1\n",
		"baseline/snapshot.yaml":     "violations:\n  \"a:F:l/c\": 1\n",
		"baseline/l/c/snapshot.yaml": "suppressions:\n  \"a:F:l/c\": 1\n",
	} {
		root := tree(t, map[string]string{file: text})
		dir, _, _ := strings.Cut(file, "/")
		want := "from an older version of golyze: delete " + filepath.Join(root, dirName, dir) + ", and run golyze baseline update"
		_, err := Load(root)
		if _, ok := errors.AsType[*OldError](err); !ok || !strings.Contains(err.Error(), want) {
			t.Errorf("%s with %q: %v, want %q", file, text, err, want)
		}
	}
	if r, err := Load(tree(t, map[string]string{"approvals/": ""})); err != nil || !r.Empty() {
		t.Errorf("an empty directory of an older golyze: %v, %v", r, err)
	}
}

// git can commit a symbolic link that leads out of the repository.
func TestRecordThroughALink(t *testing.T) {
	for name, stops := range map[string]struct{ load, write, judge bool }{
		".":                 {load: true, write: true, judge: true},
		"baseline":          {load: true, write: true},
		"baseline/l":        {load: true, write: true},
		"baseline/l/a.yaml": {load: true},
		"feedback":          {judge: true},
	} {
		other := tree(t, map[string]string{"baseline/l/a.yaml": "\"a:F\": 1\n", "feedback/": ""})
		before := filesIn(t, other)
		root := tree(t, nil)
		u, err := loadRecord(t, root).With(Counts{entryOf(t, "a:F:l/b"): 1})
		if err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, dirName, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(link), 0o755), os.Symlink(filepath.Join(other, dirName, name), link)); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(root); stops.load != (err != nil) || stops.load && !strings.Contains(err.Error(), "such as a symbolic link") {
			t.Errorf("%s is a link: %v", name, err)
		}
		// Without an error, golyze would say that it recorded something.
		if err := Write(u); stops.write != (err != nil) {
			t.Errorf("%s is a link, and the update ends with %v", name, err)
		}
		if _, err := AddJudgment(root, Judgment{Rule: "l/b", Useful: true, Entry: "a:F:l/b", At: "a/a.go:1"}); stops.judge != (err != nil) {
			t.Errorf("%s is a link, and the judgment ends with %v", name, err)
		}
		if got := filesIn(t, other); !maps.Equal(got, before) {
			t.Errorf("%s is a link, and the files where it leads are %q, want %q", name, got, before)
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
		if err == nil || !strings.Contains(err.Error(), what) || !strings.Contains(err.Error(), `m\x1b[31m\ngolyze: forged`) || escape.Needed(err.Error()) {
			t.Errorf("%s: %q", what, err)
		}
	}
	put("../go.mod", "module m\n")
	const file = "baseline/l/c.yaml"
	put(file, "\"a:F\": 1\n")
	u, err := loadRecord(t, root).With(Counts{entryOf(t, "a:F:l/c"): 2})
	if err != nil {
		t.Fatal(err)
	}
	put(file, "\"a:F\": 3\n")
	check("changed", Write(u))

	put(file, "")
	_, err = Load(root)
	check("empty", err)

	put("approvals/1.yaml", "x")
	_, err = Load(root)
	check("older", err)
}

func loadRecord(t *testing.T, root string) *Record {
	t.Helper()
	r, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func entryOf(t *testing.T, s string) Entry {
	t.Helper()
	e, err := ParseEntry(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}
