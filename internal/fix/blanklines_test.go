package fix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The edits are those of nlreturn, whitespace, wsl, wsl_v5 and
// embeddedstructfieldcheck.
func TestApplyBlankLines(t *testing.T) {
	const odd = "\nvar  odd = 1\n" // gofmt would change it
	for name, tc := range map[string]struct {
		text, want string
		fixes      [][]change
		left       int
	}{
		"before a statement": {
			text:  "package a\n\nfunc f() int {\n\tg()\n\treturn 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg()\n\n\treturn 1\n}\n",
			fixes: [][]change{{{"g()\n\t", "", "\n"}}},
		},
		"on the line before": {
			text:  "package a\n\nfunc f() int {\n\tg()  \n\treturn 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg()\n\n\treturn 1\n}\n",
			fixes: [][]change{{{"g()", "", "\n"}}},
		},
		"from two rules": {
			text:  "package a\n\nfunc f() int {\n\tg()\n\treturn 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg()\n\n\treturn 1\n}\n",
			fixes: [][]change{{{"g()\n\t", "", "\n"}}, {{"g()\n", "", "\n"}}, {{"g()", "", "\n"}}},
		},
		"twice in one fix": {
			text:  "package a\n\nfunc f() int {\n\tg()\n\treturn 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg()\n\n\treturn 1\n}\n",
			fixes: [][]change{{{"g()", "", "\n"}, {"g()\n\t", "", "\n"}}},
		},
		"one too many": {
			text:  "package a\n\ntype t struct {\n\tT\n\tm int\n}\n",
			want:  "package a\n\ntype t struct {\n\tT\n\n\tm int\n}\n",
			fixes: [][]change{{{"T\n\t", "", "\n\n"}}},
		},
		"to lines that are too many": {
			text:  "package a\n\ntype t struct {\n\tT\n\n\t\n\n\tm int\n}\n",
			want:  "package a\n\ntype t struct {\n\tT\n\n\tm int\n}\n",
			fixes: [][]change{{{"\t\n\n\t", "", "\n\n"}}},
		},
		"to a line that is there": {
			text: "package a\n\ntype t struct {\n\tT\n\t// c\n\n\tm int\n}\n", want: "", left: 1,
			fixes: [][]change{{{"c\n\n\t", "", "\n\n"}}},
		},
		"within a line": {
			text:  "package a\n\nfunc f() int {\n\tg(); return 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg();\n\treturn 1\n}\n",
			fixes: [][]change{{{"g(); ", "", "\n"}}},
		},
		"in place of a comment": {
			text:  "package a\n\nfunc f() {\n\tg()\n\t// c\n\n\th()\n}\n",
			want:  "package a\n\nfunc f() {\n\tg()\n\th()\n}\n",
			fixes: [][]change{{{"g()", "\n\t// c\n\n\t", "\n"}}},
		},
		"at the start of a block": {
			text:  "package a\n\nfunc f() {\n\n\t\n\tg()\n}\n",
			want:  "package a\n\nfunc f() {\n\tg()\n}\n",
			fixes: [][]change{{{"{", "\n\n\t\n\t", "\n"}}, {{"{\n", "\n\t\n", ""}}},
		},
		"at the end of a block": {
			text:  "package a\n\nfunc f() {\n\tif x {\n\t\tg()\n\n\t}\n}\n",
			want:  "package a\n\nfunc f() {\n\tif x {\n\t\tg()\n\t}\n}\n",
			fixes: [][]change{{{"g()", "\n\n\t", "\n"}}},
		},
		"above a suppression": {
			text:  "package a\n\nfunc f() int {\n\tg()\n\t//golyze:ignore r ok\n\treturn 1\n}\n",
			want:  "package a\n\nfunc f() int {\n\tg()\n\n\t//golyze:ignore r ok\n\treturn 1\n}\n",
			fixes: [][]change{{{"ok\n\t", "", "\n"}}},
		},
		"in a string": {
			text:  "package a\n\nvar a = `\n\tb\n\tc`\n",
			want:  "package a\n\nvar a = `\n\tb\n\t\n\n\nc`\n",
			fixes: [][]change{{{"b\n\t", "", "\n\n\n"}}},
		},
		"beside another edit of the fix": {
			text:  "package a\n\nfunc f() {\n\tg()\n\th()\n}\n",
			want:  "package a\n\nfunc f() {\n\t\nh()\n}\n",
			fixes: [][]change{{{"\t", "g()\n\t", ""}, {"g()\n\t", "", "\n"}}},
		},
		"text above the first line": {
			text:  "package a\n",
			want:  "// A.\n\npackage a\n",
			fixes: [][]change{{{"", "", "// A.\n\n"}}},
		},
		"other text": {
			text:  "package a\n\nfunc f() {\n\tg()\n}\n",
			want:  "package a\n\nfunc f() {\n\tg()\n\th()\n}\n",
			fixes: [][]change{{{"g()\n", "", "\th()\n"}}},
		},
	} {
		apply := func(t *testing.T, end func(string) string, after string) {
			t.Helper()
			text, want := end(tc.text+after), ""
			if tc.want != "" {
				want = end(tc.want + after)
			}
			var fixes [][]change
			for _, f := range tc.fixes {
				var cs []change
				for _, c := range f {
					cs = append(cs, change{end(c.at), end(c.old), c.new})
				}
				fixes = append(fixes, cs)
			}
			file := filepath.Join(t.TempDir(), "a.go")
			write(t, file, text)
			files, applied, err := apply(os.ReadFile, fixesIn(t, file, text, fixes))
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
			if got != want || left != tc.left {
				t.Errorf("got %q and %d left, want %q and %d", got, left, want, tc.left)
			}
		}
		t.Run(name, func(t *testing.T) { apply(t, func(s string) string { return s }, odd) })
		t.Run(name+" with CRLF", func(t *testing.T) { apply(t, crlf, odd) })
	}
}

func crlf(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }

// go/ast does not count the \r in a comment, so that the edits of whitespace and
// wsl start in it, and those of wsl_v5 at a line in it.
func TestApplyAfterCommentWithCRLF(t *testing.T) {
	text := crlf("package a\n\nfunc f() {\n\tg()\n\t/* b\n\t   c\n\t   d\n\t   e\n\t   f\n\t*/\n\n}\n\nfunc h() {\n\t/* d */\n}\n")
	want := strings.Replace(text, "*/\r\n\r\n}", "*/\r\n}", 1)
	for _, tail := range []string{"", "\r\nvar  odd = 1\r\n"} {
		for _, c := range []change{
			{"", "f\r\n\t*/\r\n\r\n", "\n"},
			{"f\r\n", "\t*/\r\n\r\n", ""},
			{"e\r\n", "\t   f\r\n\t*/\r\n\r\n", ""},
		} {
			file := filepath.Join(t.TempDir(), "a.go")
			write(t, file, text+tail)
			files, _, err := apply(os.ReadFile, fixesIn(t, file, text+tail, [][]change{{c}}))
			if err != nil || len(files) != 1 || string(files[0].After) != want+tail {
				t.Errorf("%q: got %+v, %v, want %q", c, files, err, want+tail)
			}
		}
	}
}

// Nothing is blank there: the end that go/ast gives is lines above.
func TestApplyInCommentWithCRLF(t *testing.T) {
	for name, tc := range map[string]struct {
		text string
		fix  change
	}{
		"lines of the comment":      {"package a\n\nfunc f() {\n\t/*\n\t1\n\t2\n\t3\n\t4\n\t5\n\t6\n\t7\n\t8\n\t9\n\t*/ g()\n}\n", change{"8\n", "\t9\n", ""}},
		"what a suppression covers": {"package a\n\nfunc f() {\n\t//golyze:ignore r ok\n\t/* a\n\t   b */\n\n\tg()\n}\n", change{" b ", "*/\n\n\t", "\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			file, text := filepath.Join(t.TempDir(), "a.go"), crlf(tc.text)
			write(t, file, text)
			tc.fix.at, tc.fix.old = crlf(tc.fix.at), crlf(tc.fix.old)
			files, applied, err := apply(os.ReadFile, fixesIn(t, file, text, [][]change{{tc.fix}}))
			if err != nil || len(files) > 0 || applied[0] {
				t.Errorf("got %+v, %v, %v, want no change", files, applied, err)
			}
		})
	}
}

// A file that only its line ends keep from being formatted stays so.
func TestApplyFormatsWithCRLF(t *testing.T) {
	text := crlf("package a\n\nfunc f() {\n\tvar a int\n\tvar b int\n}\n")
	file := filepath.Join(t.TempDir(), "a.go")
	write(t, file, text)
	files, _, err := apply(os.ReadFile, fixesIn(t, file, text, [][]change{{{"{\r\n\t", "var a int\r\n\tvar b int", "var (\na int\nb int\n)"}}}))
	want := crlf("package a\n\nfunc f() {\n\tvar (\n\t\ta int\n\t\tb int\n\t)\n}\n")
	if err != nil || len(files) != 1 || string(files[0].After) != want {
		t.Errorf("got %+v, %v, want %q", files, err, want)
	}
}
