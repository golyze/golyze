package fix

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/report"
)

func TestLeft(t *testing.T) {
	const text = "package p\n\nfunc f(x interface{}) {\n\ta := 1\n\tprintln(a)\n\tgo f(nil)\n}\n"
	const imports = "package p\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n)\n\nvar _, _ = fmt.Sprint, strings.Fields\n\nvar v = \"\" + \"\"\n"
	const lines = "package p\n\nvar a = func() int { g(1); return 1 }\nvar b = func() int { g(2); return 2 }\n"
	type edits = [][2]string // what to replace in the text by what
	blank, noBlank := edits{{"\tgo f", "\n\tgo f"}}, edits{{"\n\n\tgo f", "\n\tgo f"}}
	for _, tc := range []struct {
		name, text string
		passes     [][]edits
		want       string // the fixes that are left, as <pass>.<fix>
	}{
		{"one pass", text, [][]edits{{blank}}, "0.0"},
		{"undone", text, [][]edits{{blank}, {noBlank}}, ""},
		{"undone among others", text, [][]edits{
			{blank, {{"interface{}", "any"}}},
			{noBlank, {{"a := 1", "a := 2"}}},
			{{{"\tprintln(a)", "\n\tprintln(a)"}}},
		}, "0.1 1.1 2.0"},
		{"done again", text, [][]edits{{blank}, {noBlank}, {blank}}, "2.0"},
		{"a longer circle", text, [][]edits{{{{"a := 1", "a := 2"}}}, {{{"a := 2", "a := 3"}}}, {{{"a := 3", "a := 1"}}}}, ""},
		{"a circle after another fix", text, [][]edits{{{{"a := 1", "a := 2"}}}, {{{"a := 2", "a := 3"}}}, {{{"a := 3", "a := 2"}}}}, "0.0"},
		{"changed again", text, [][]edits{{{{"println(a)", "print(a)"}}}, {{{"\tprint(a)\n", ""}}}}, "0.0 1.0"},
		{"a part of a fix", text, [][]edits{{{{"a := 1", "a := 2"}, {"println(a)", "print(a)"}}}, {{{"a := 2", "a := 1"}}}}, "0.0"},
		{"the same text elsewhere", text, [][]edits{{{{"\tprintln(a)\n", ""}}}, {{{"\ta := 1\n", "\ta := 1\n\tprintln(a)\n\tprintln(a)\n"}}}}, "0.0 1.0"},
		{"formatted", text, [][]edits{{{{"\tgo f", "\n\n\n\tgo f"}}}, {noBlank}}, ""},
		{"broken into lines", lines, [][]edits{{{{"return 1", "\nreturn 1"}}, {{"return 2", "\nreturn 2"}}}, {{{"g(1)", "g(3)"}}}}, "0.0 0.1 1.0"},
		{"in another order", imports, [][]edits{{{{"\t\"strings\"", "\t\"strings\"\n\t\"errors\""}, {"\"\" + \"\"", "errors.New(\"\")"}}}, {{{"\"fmt\"", "f \"fmt\""}, {"fmt.Sprint", "f.Sprint"}}}}, "0.0 1.0"},
		{
			"with an import that gofmt sorts", imports,
			[][]edits{{{{"\t\"strings\"", "\t\"strings\"\n\t\"errors\""}, {"\"\" + \"\"", "errors.ErrUnsupported"}}}, {{{"\t\"errors\"\n", ""}, {"errors.ErrUnsupported", "\"\" + \"\""}}}},
			"",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var passes []*Pass
			now := tc.text
			for _, fixes := range tc.passes {
				var in []*report.Fix
				for _, edits := range fixes {
					f := &report.Fix{}
					for _, e := range edits {
						at := strings.Index(now, e[0])
						if at < 0 {
							t.Fatalf("no %q in:\n%s", e[0], now)
						}
						f.Edits = append(f.Edits, report.Edit{File: "a.go", Of: report.IDOf([]byte(now)), Start: at, End: at + len(e[0]), Text: e[1]})
					}
					in = append(in, f)
				}
				p, err := Make(func(string) ([]byte, error) { return []byte(now), nil }, in)
				if err != nil {
					t.Fatal(err)
				}
				for i, made := range p.Made {
					if made == nil {
						t.Fatalf("pass %d, fix %d is not applied", len(passes), i)
					}
				}
				passes, now = append(passes, p), string(p.Files[0].After)
			}
			var got []string
			for i, fixes := range Left(passes) {
				for j, left := range fixes {
					if left {
						got = append(got, fmt.Sprintf("%d.%d", i, j))
					}
				}
			}
			if !reflect.DeepEqual(got, strings.Fields(tc.want)) && len(got)+len(tc.want) > 0 {
				t.Errorf("left are %v, want %s, in:\n%s", got, tc.want, now)
			}
		})
	}
}
