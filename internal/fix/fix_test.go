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
			f.Edits = append(f.Edits, report.Edit{File: name, Start: start, End: start + len(c.old), Text: c.new})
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
			text: "one", want: "",
			fixes: [][]change{{{"", "one", "one"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "a.go")
			write(t, file, tc.text)
			files, left, err := Apply(fixesIn(t, file, tc.text, tc.fixes))
			if err != nil {
				t.Fatal(err)
			}
			got := ""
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
	if _, _, err := Apply(fixes); err == nil || !strings.Contains(err.Error(), "changed while golyze ran") {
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
