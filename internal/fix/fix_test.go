package fix

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

// change is an edit written as the text to find in the file.
type change struct{ at, old, new string }

// fixesIn makes fixes of the changes in text: each replaces old, which
// follows at.
func fixesIn(t *testing.T, name, text string, fixes [][]change) []*report.Fix {
	t.Helper()
	var out []*report.Fix
	for _, changes := range fixes {
		f := &report.Fix{}
		for _, c := range changes {
			i := strings.Index(text, c.at+c.old)
			if i < 0 {
				t.Fatalf("no %q in %q", c.at+c.old, text)
			}
			start := i + len(c.at)
			f.Edits = append(f.Edits, report.Edit{File: name, Of: report.IDOf([]byte(text)), Start: start, End: start + len(c.old), Text: c.new})
		}
		out = append(out, f)
	}
	return out
}

func TestApply(t *testing.T) {
	for name, tc := range map[string]struct {
		text, want string
		fixes      [][]change
		left       int
	}{
		"apart": {
			text: "one two three", want: "1 two 3",
			fixes: [][]change{{{"", "one", "1"}}, {{"", "three", "3"}}},
		},
		"the same fix of two variants": {
			text: "one two", want: "1 two",
			fixes: [][]change{{{"", "one", "1"}}, {{"", "one", "1"}}},
		},
		"a shared edit": {
			text: "import: one two", want: "import slices: 1 2",
			fixes: [][]change{{{"import", "", " slices"}, {"", "one", "1"}}, {{"import", "", " slices"}, {"", "two", "2"}}},
		},
		"the same brackets of two variants": {
			text: "one two", want: "f(one) two",
			fixes: [][]change{{{"", "", "f("}, {"one", "", ")"}}, {{"", "", "f("}, {"one", "", ")"}}},
		},
		"the same bracket for two calls": {
			text: "x.F(1).F(2)", want: "F(x, 1).F(2)", left: 1,
			fixes: [][]change{{{"", "", "F("}, {"x", ".F(", ", "}}, {{"", "", "F("}, {"1)", ".F(", ", "}}},
		},
		"another edit at a shared place": {
			text: "import: one two", want: "import slices: 1 two", left: 1,
			fixes: [][]change{{{"import", "", " slices"}, {"", "one", "1"}}, {{"import", "", " maps"}, {"", "two", "2"}}},
		},
		"overlapping, and one after it": {
			text: "one two three", want: "1 3", left: 1,
			fixes: [][]change{{{"", "one two", "1"}}, {{"", "two", "2"}}, {{"", "three", "3"}}},
		},
		"within another": {
			text: "one two three", want: "2 three", left: 1,
			fixes: [][]change{{{"", "one two", "2"}}, {{"one ", "", "x"}}},
		},
		"around another": {
			text: "one two three", want: "one 2 three", left: 1,
			fixes: [][]change{{{"", "two", "2"}}, {{"", "one two three", "x"}}},
		},
		"touching": {
			text: "f(x)", want: "f(x.String())", left: 1,
			fixes: [][]change{{{"x", "", ".String()"}}, {{"f(", "x", "y"}}},
		},
		"two insertions of one fix at one place": {
			text: "ab", want: "a12b",
			fixes: [][]change{{{"a", "", "1"}, {"a", "", "2"}}},
		},
		"nothing of a fix that cannot apply wholly": {
			text: "one two", want: "1 two", left: 1,
			fixes: [][]change{{{"", "one", "1"}}, {{"", "one", "x"}, {"", "two", "2"}}},
		},
		"gofmt accepted it": {
			text: "package a\n\nvar (\n\ta  = 1\n\tbb = 2\n)\n", want: "package a\n\nvar (\n\ta   = 1\n\tbbb = 2\n)\n",
			fixes: [][]change{{{"\t", "bb", "bbb"}}},
		},
		"gofmt did not accept it": {
			text: "package a\n\nvar (\n\ta = 1\n\tbb = 2\n)\n", want: "package a\n\nvar (\n\ta = 1\n\tbbb = 2\n)\n",
			fixes: [][]change{{{"\t", "bb", "bbb"}}},
		},
		"no change": {
			text: "one", want: "", left: 1,
			fixes: [][]change{{{"", "one", "one"}}},
		},
		"no change beside a fix that has one": {
			text: "one two", want: "one 2", left: 1,
			fixes: [][]change{{{"", "one", "one"}}, {{"", "two", "2"}}},
		},
		"a fix that breaks the syntax": {
			text: "package a\n\nvar a = 1\n", want: "package a\n\nvar a = (\n",
			fixes: [][]change{{{"= ", "1", "("}}},
		},
		"an import below a suppression": {
			text:  "package a\n\nimport (\n\t//golyze:ignore r ok\n\t\"example.com/a\"\n)\n",
			want:  "package a\n\nimport \"slices\"\n\nimport (\n\t//golyze:ignore r ok\n\t\"example.com/a\"\n)\n",
			fixes: [][]change{{{"ok\n\t", "", "\"slices\"\n\n\t"}}},
		},
		// gofmt sorts it before the other.
		"an import after a suppressed one": {
			text:  "package a\n\nimport (\n\t\"os\"\n\n\t//golyze:ignore r ok\n\t\"example.com/b\"\n)\n",
			want:  "package a\n\nimport \"example.com/a\"\n\nimport (\n\t\"os\"\n\n\t//golyze:ignore r ok\n\t\"example.com/b\"\n)\n",
			fixes: [][]change{{{"b\"\n", "", "\t\"example.com/a\"\n"}}},
		},
		"an import below a suppression, after a comment": {
			text:  "package a\n\nimport (\n\t//golyze:ignore r ok\n\t/* b */ \"example.com/b\"\n)\n",
			want:  "package a\n\nimport \"slices\"\n\nimport (\n\t//golyze:ignore r ok\n\t/* b */ \"example.com/b\"\n)\n",
			fixes: [][]change{{{"/* b */ ", "", "\"slices\"\n\n\t"}}},
		},
		"a declaration below a suppression, after a comment": {
			text:  "package a\n\n//golyze:ignore r ok\n/* b */ import \"b\"\n",
			want:  "package a\n\nimport \"slices\"\n\n//golyze:ignore r ok\n/* b */ import \"b\"\n",
			fixes: [][]change{{{"/* b */ ", "", "import \"slices\"\n\n"}}},
		},
		"an import in a group with a comment at the end of a line": {
			text:  "package a\n\nimport (\n\t\"os\" //golyze:ignore r ok\n)\n",
			want:  "package a\n\nimport (\n\t\"errors\"\n\t\"os\" //golyze:ignore r ok\n)\n",
			fixes: [][]change{{{"(\n\t", "", "\"errors\"\n\t"}}},
		},
		"suppressed code that goes away": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg()\n\th()\n}\n", want: "", left: 2,
			fixes: [][]change{{{"ok\n", "\tg()\n", ""}}, {{"ok\n\t", "g()", ""}}},
		},
		"code before a suppression that goes away": {
			text: "package a\n\nfunc f() {\n\tg() //golyze:ignore r ok\n\th()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"{\n\t", "g()", ""}}},
		},
		"suppressed code that goes away with its comment": {
			text:  "package a\n\nfunc f() {\n\tg() //golyze:ignore r ok\n\th()\n}\n",
			want:  "package a\n\nfunc f() {\n\th()\n}\n",
			fixes: [][]change{{{"{\n", "\tg() //golyze:ignore r ok\n", ""}}},
		},
		"other text for suppressed code": {
			text:  "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg()\n\tg() //golyze:ignore r ok\n}\n",
			want:  "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\th()\n\ti() //golyze:ignore r ok\n}\n",
			fixes: [][]change{{{"ok\n\t", "g()", ""}, {"ok\n\t", "", "h()"}}, {{"g()\n\t", "g()", "i()"}}},
		},
		"a line before the comment of the line": {
			text: "package a\n\nfunc f() {\n\tg() //golyze:ignore r ok\n}\n", want: "", left: 1,
			fixes: [][]change{{{"\tg()", "", "\n\th()"}}},
		},
		"lines before a line with a comment": {
			text:  "package a\n\nfunc f() {\n\tg() //golyze:ignore r ok\n}\n",
			want:  "package a\n\nfunc f() {\n\th()\n\tg() //golyze:ignore r ok\n}\n",
			fixes: [][]change{{{"{\n\t", "", "h()\n\t"}}},
		},
		"more lines for a suppressed one": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n\t", "", "h()\n\t_ = "}}},
		},
		"a group of a suppressed declaration and others": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tvar a int\n\tvar b int\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n\t", "var a int\n\tvar b int", "var (\n\t\ta int\n\t\tb int\n\t)"}}},
		},
		// The comment does not cover the block.
		"a line for a suppressed loop and its block": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tfor {\n\t\tg()\n\t}\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n\t", "for {\n\t\tg()\n\t}", "h()"}}},
		},
		"text on a suppressed line from a loop that another edit removes": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\ta = false\n\tfor {\n\t\tg()\n\t}\n}\n", want: "", left: 1,
			fixes: [][]change{{{"a = ", "false", "g()"}, {"false\n", "\tfor {\n\t\tg()\n\t}\n", ""}}},
		},
		"a comment that comes to stand above the next declaration": {
			text: "package a\n\n//golyze:ignore r ok\n\nvar a = 1\nvar b = 2\nvar c = 3\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n", "\nvar a = 1", "// gone"}}},
		},
		"an import and a call far below it, below a comment": {
			text:  "package a\n\nimport \"os\"\n\nvar a = os.Args\n\nvar b = 1\n\nvar c = 2\n\n//golyze:ignore r ok\nvar d = 3\n\nvar e = 4\n",
			want:  "package a\n\nimport \"slices\"\n\nimport \"os\"\n\nvar a = os.Args\n\nvar b = 1\n\nvar c = 2\n\n//golyze:ignore r ok\nvar d = slices.Max(a)\n\nvar e = 4\n",
			fixes: [][]change{{{"package a\n\n", "", "import \"slices\"\n\n"}, {"var d = ", "3", "slices.Max(a)"}}},
		},
		"other text for the start of a suppressed loop": {
			text:  "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tfor i := 0; i < 3; i++ {\n\t\tg()\n\t}\n}\n",
			want:  "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tfor i := range 3 {\n\t\tg()\n\t}\n}\n",
			fixes: [][]change{{{"for i := ", "0; i < 3; i++", "range 3"}}},
		},
		"the lines between a comment and the next code": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n", "\n", ""}}},
		},
		"suppressed code that becomes a comment": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg()\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n\t", "g()", "// g()"}}},
		},
		"suppressed code that goes away without its remark": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg() // for now\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok\n\t", "g()", ""}}},
		},
		"lines at the end of a comment": {
			text: "package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\tg()\n}\n", want: "", left: 1,
			fixes: [][]change{{{"ok", "", "\n\th()"}}},
		},
		"a suppressed import for another": {
			text: "package a\n\n//golyze:ignore r ok\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n", want: "", left: 1,
			fixes: [][]change{{{"(\n", "\t\"fmt\"\n", ""}, {"\"os\"", "", "\n\t\"log\""}}},
		},
		// Formatted, the other import would be below the comment.
		"another path for a suppressed import": {
			text:  "package a\n\nimport (\n\t//golyze:ignore r ok\n\t\"example.com/a\"\n\t\"example.com/b\"\n)\n",
			want:  "package a\n\nimport (\n\t//golyze:ignore r ok\n\t\"maps\"\n\t\"example.com/b\"\n)\n",
			fixes: [][]change{{{"ok\n\t", "\"example.com/a\"", "\"maps\""}}},
		},
		"another path beside a comment that gofmt moves along": {
			text:  "package a\n\nimport (\n\t\"example.com/a\" //golyze:ignore r a\n\t\"example.com/b\" //golyze:ignore r b\n)\n",
			want:  "package a\n\nimport (\n\t\"example.com/b\" //golyze:ignore r b\n\t\"maps\"          //golyze:ignore r a\n)\n",
			fixes: [][]change{{{"(\n\t", "\"example.com/a\"", "\"maps\""}}},
		},
		"a comment at the end of the file": {
			text:  "package a\n\nvar a = 1\n\n//golyze:ignore r ok\n",
			want:  "package a\n\nvar a = 2\n\n//golyze:ignore r ok\n",
			fixes: [][]change{{{"a = ", "1", "2"}}},
		},
		"text for a doc comment": {
			text:  "package a\n\n// F does it.\n//\n//golyze:ignore r ok\nfunc F() {}\n",
			want:  "package a\n\n// F does it.\n//\n// Deprecated: use G.\n//\n//golyze:ignore r ok\nfunc F() {}\n",
			fixes: [][]change{{{"ok\n", "", "//\n// Deprecated: use G.\n"}}},
		},
		"an import in a suppressed group": {
			text:  "package a\n\n// Doc.\n//golyze:ignore r ok\nimport (\n\t\"os\"\n)\n",
			want:  "package a\n\nimport \"slices\"\n\n// Doc.\n//golyze:ignore r ok\nimport (\n\t\"os\"\n)\n",
			fixes: [][]change{{{"(\n\t", "", "\"slices\"\n\t"}}},
		},
		"imports at the end of a suppressed group": {
			text:  "package a\n\n//golyze:ignore r ok\nimport (\n\t\"os\"\n)\n",
			want:  "package a\n\nimport (\n\t\"example.com/a\"\n\tb \"example.com/b\"\n)\n\n//golyze:ignore r ok\nimport (\n\t\"os\"\n)\n",
			fixes: [][]change{{{"\"os\"\n", "", "\t\"example.com/a\"\n\tb \"example.com/b\"\n"}}},
		},
		"lines below a suppression": {
			text:  "package a\n\nfunc f() {\n\tg()\n\t//golyze:ignore r ok\n\tg()\n}\n",
			want:  "package a\n\nfunc f() {\n\tg()\n\th()\n\ti()\n\t//golyze:ignore r ok\n\tg()\n}\n",
			fixes: [][]change{{{"ok\n", "", "\th()\n"}, {"ok\n\t", "", "i()\n\t"}}},
		},
		"lines below a suppression and a comment with CRLF": {
			text:  "package a\r\n\r\nfunc f() {\r\n\t//golyze:ignore r ok\r\n\t/*\r\n\t\ta\r\n\t\tb\r\n\t\tc\r\n\t*/\r\n\tg()\r\n}\r\n",
			want:  "package a\r\n\r\nfunc f() {\r\n\th()\r\n\t//golyze:ignore r ok\r\n\t/*\r\n\t\ta\r\n\t\tb\r\n\t\tc\r\n\t*/\r\n\tg()\r\n}\r\n",
			fixes: [][]change{{{"\t*/\r\n\t", "", "h()\n\t"}}},
		},
		"text before suppressed code": {
			text:  "package a\n\n//golyze:ignore r ok\nvar a = 1\n",
			want:  "package a\n\n//golyze:ignore r ok\nvar b, a = 1, 1\n",
			fixes: [][]change{{{"var ", "", "b, "}, {"= ", "", "1, "}}},
		},
		"a line for a suppression": {
			text:  "package a\n\n//golyze:ignore r ok\nvar a = 1\n",
			want:  "package a\n\nvar b = 1\nvar a = 1\n",
			fixes: [][]change{{{"", "//golyze:ignore r ok\n", ""}, {"ok\n", "", "var b = 1\n"}}},
		},
		"no change once formatted": {
			text: "package a\n\nvar a = 1\n", want: "", left: 1,
			fixes: [][]change{{{"a", " = ", "  = "}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "a.go")
			write(t, file, tc.text)
			files, applied, err := apply(os.ReadFile, fixesIn(t, file, tc.text, tc.fixes))
			if err != nil {
				t.Fatal(err)
			}
			got, left := "", 0
			for _, ok := range applied {
				if !ok {
					left++
				}
			}
			for _, f := range files {
				got += string(f.After)
			}
			if got != tc.want || left != tc.left {
				t.Errorf("got %q and %d left, want %q and %d", got, left, tc.want, tc.left)
			}
		})
	}
}

func TestApplyToAShorterFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.go")
	fixes := fixesIn(t, file, "one two", [][]change{{{"", "two", "2"}}})
	write(t, file, "one")
	if _, _, err := apply(os.ReadFile, fixes); err == nil || !strings.Contains(err.Error(), "about another text of the file") {
		t.Errorf("got %v", err)
	}
}

// The output, applied by git in a directory of a repository, gives what Apply
// returned.
func TestWriteDiff(t *testing.T) {
	t.Chdir(t.TempDir())
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.Mkdir("sub", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	var long strings.Builder
	for i := range 30 {
		fmt.Fprintf(&long, "same %d\n", i)
	}
	files := []File{
		{Name: "a.go", Before: []byte("one\n" + long.String() + "two\n"), After: []byte("1\n" + long.String() + "2\n")},
		{Name: "no newline.go", Before: []byte("one\ntwo"), After: []byte("one\n2")},
		{Name: "sub/crlf.go", Before: []byte("one\r\ntwo\r\n"), After: []byte("one\r\n2\r\n")},
		{Name: "é\"q\\.go", Before: []byte("one\n"), After: []byte("one\n\n")},
		{Name: "tab\tand\nline.go", Before: []byte("one\n"), After: []byte("")},
	}
	for _, f := range files {
		write(t, f.Name, string(f.Before))
	}
	var out bytes.Buffer
	if err := WriteDiff(&out, files, func(name string) string { return name }); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "apply", "-p1")
	cmd.Stdin = bytes.NewReader(out.Bytes())
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s\n%s", err, msg, out.String())
	}
	for _, f := range files {
		got, err := os.ReadFile(f.Name)
		if err != nil || !bytes.Equal(got, f.After) {
			t.Errorf("%q: %q, %v, want %q", f.Name, got, err, f.After)
		}
	}
	if n := strings.Count(out.String(), "same "); n != 6 {
		t.Errorf("%d lines of context, want 6:\n%s", n, out.String())
	}
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// apply returns the files that change, and which of the fixes changed one.
func apply(read func(name string) ([]byte, error), fixes []*report.Fix) (files []File, applied []bool, err error) {
	p, err := Make(read, fixes)
	if err != nil {
		return nil, nil, err
	}
	for _, made := range p.Made {
		applied = append(applied, made != nil)
	}
	return p.Files, applied, nil
}
