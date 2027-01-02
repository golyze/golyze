package changed

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/report"
)

// badIn returns a finding for every line with a call of bad below a directory.
func badIn(t *testing.T, top string) []report.Issue {
	t.Helper()
	var out []report.Issue
	err := filepath.WalkDir(top, func(file string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || filepath.Ext(file) != ".go" {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, data, parser.ParseComments)
		if err != nil {
			return err
		}
		decls := baseline.DeclsOf(fset, f, file)
		for i, line := range strings.Split(string(data), "\n") {
			if at := strings.Index(line, "bad("); at >= 0 {
				out = append(out, report.Issue{Rule: "bad", Text: "a bad call", Pos: token.Position{Filename: file, Line: i + 1, Column: at + 1}, Place: report.Place{Decl: decls.At(i+1, at+1)}})
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// On a branch that lacks commits of the revision, a finding in what they added is not what
// one in the branch's own code was, however alike the two are. What either side renamed,
// moved or edited stays an old one.
func TestMatchOnABranchBehindTheRevision(t *testing.T) {
	type files = map[string]string
	const (
		two    = "package p\n\nfunc F() {\n\ta()\n\tb()\n}\n\nfunc G() {\n\tc()\n\td()\n}\n"
		ignore = " //golyze:ignore bad why"
	)
	in := func(text, after, add string) string { return strings.Replace(text, after, after+add, 1) }
	line := func(name string) string { return "package p\n\nfunc " + name + "() { bad(1) }\n" }
	long := func(name, more string) string {
		return "package p\n\n// " + name + " does it.\nfunc " + name + "() {\n\tone()\n\tbad(1)\n\ttwo()\n\tthree()\n" + more + "}\n"
	}
	other := "package p\n\ntype T int\n\nfunc (t T) M(n int) int {\n\tif n > 0 {\n\t\tbad(1)\n\t}\n\treturn n\n}\n"
	unrelated := files{"z.go": "package p\n\nvar Z = 1\n"}
	for _, test := range []struct {
		name         string
		base, theirs files
		// ours are the commits of the branch. The last one is not committed.
		ours []files
		want string
	}{
		{"alike on one line", nil, files{"m.go": line("Theirs")}, []files{{"n.go": line("Ours")}}, "n.go:3"},
		{"alike in files that git takes for a rename", nil, files{"m.go": long("Theirs", "")}, []files{{"n.go": long("Ours", "")}}, "n.go:6"},
		{"the same name in another package", nil, files{"m/x.go": long("New", "")}, []files{{"n/x.go": long("New", "")}}, "n/x.go:6"},
		{"the same line in another function", nil, files{"m.go": line("Theirs") + "\nfunc H() {\n\tbad(1)\n}\n"}, []files{{"n.go": other}}, "n.go:7"},
		{"the same line in old functions", files{"a.go": two}, files{"a.go": in(two, "\ta()\n", "\tbad(1)\n")}, []files{{"a.go": in(two, "\tc()\n", "\tbad(1)\n")}}, "a.go:10"},
		{"functions at the end of one file", files{"a.go": two}, files{"a.go": two + "\nfunc Theirs() {\n\tbad(1)\n}\n"}, []files{{"a.go": two + "\nfunc Ours() {\n\tbad(1)\n}\n"}}, "a.go:14"},
		{"other lines of one function", files{"a.go": two}, files{"a.go": in(two, "\ta()\n", "\tbad(1)\n")}, []files{{"a.go": in(two, "\tb()\n", "\tbad(2)\n")}}, "a.go:6"},
		{"the same line beside a renamed function", files{"a.go": long("Old", "")}, files{"m.go": long("Theirs", "")}, []files{{"a.go": long("Renamed", ""), "n.go": long("Ours", "")}}, "a.go:6"},
		{"suppressions on the same line", nil, files{"m.go": strings.Replace(other, "bad(1)", "ok()"+ignore, 1)}, []files{{"n.go": "package p\n\nfunc F() {\n\tok()" + ignore + "\n}\n"}}, "n.go:4 //golyze:ignore"},

		{"the branch renamed it", files{"a.go": line("Old")}, files{"m.go": line("Mine")}, []files{{"a.go": line("Renamed")}}, ""},
		{"the branch moved the package", files{"p/a.go": long("Old", "")}, files{"p/a.go": long("Old", "\tfour()\n")}, []files{{"p/a.go": "", "q/a.go": long("Old", "")}}, ""},
		{"the branch moved the line", files{"a.go": in(two, "\ta()\n", "\tbad(1)\n")}, unrelated, []files{{"a.go": in(two, "\tc()\n", "\tbad(1)\n")}}, ""},
		{"the revision renamed it", files{"a.go": long("Old", "")}, files{"a.go": long("Renamed", "")}, []files{{"a.go": long("Old", "\tfour()\n")}}, ""},
		{"the revision moved it to another package", files{"a.go": long("Old", ""), "q/b.go": "package p\n"}, files{"a.go": "package p\n", "q/b.go": long("Old", "")}, []files{{"z.go": "package p\n"}}, ""},
		{"the revision moved the package", files{"p/a.go": long("Old", "")}, files{"p/a.go": "", "q/a.go": long("Old", "")}, []files{{"p/a.go": strings.Replace(long("Old", ""), "bad(1)", "bad(2)", 1)}}, ""},
		{"both renamed it", files{"a.go": line("Old")}, files{"a.go": line("Theirs")}, []files{{"a.go": line("Ours")}}, ""},
		{"both edited the line", files{"a.go": long("F", "")}, files{"a.go": strings.Replace(long("F", ""), "bad(1)", "bad(x)", 1)}, []files{{"a.go": strings.Replace(long("F", ""), "bad(1)", "bad(y)", 1)}}, ""},
		{"both have the same code", nil, files{"m.go": long("F", "")}, []files{{"m.go": long("F", "\tfour()\n")}}, ""},
		{"renamed after a squash merge", nil, files{"m.go": line("Part")}, []files{{"m.go": line("Part")}, {"m.go": line("Renamed")}, nil}, ""},
		{"moved after a squash merge", nil, files{"p/m.go": long("Part", "")}, []files{{"p/m.go": long("Part", "")}, {"p/m.go": "", "q/m.go": long("Part", "")}}, ""},
		{"edited after a squash merge", nil, files{"m.go": long("Part", "")}, []files{{"m.go": long("Part", "")}, {"m.go": strings.Replace(long("Part", ""), "bad(1)", "bad(2)", 1)}}, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			base := files{"go.mod": "module m\n"}
			maps.Copy(base, test.base)
			r := newRepo(t, base)
			put := func(files files) {
				t.Helper()
				for name, text := range files {
					if text != "" {
						r.write(map[string]string{name: text})
					} else if err := os.Remove(filepath.Join(r.Root, name)); err != nil {
						t.Fatal(err)
					}
				}
			}
			r.run("checkout", "-q", "-b", "topic")
			r.run("checkout", "-q", "main")
			put(test.theirs)
			r.commit()
			r.ref = r.reference("main")
			r.run("checkout", "-q", "topic")
			for i, files := range test.ours {
				put(files)
				if i < len(test.ours)-1 {
					r.commit()
				}
			}

			diff, err := r.Diff(r.ref)
			if err != nil {
				t.Fatal(err)
			}
			tree := r.before(t.TempDir())
			defer tree.Close()
			same := func(_ string, data []byte) []byte { return data }
			edits, err := r.Edits(r.ref, diff, same)
			if err != nil {
				t.Fatal(err)
			}
			added, _, err := Match(diff, edits, tree, badIn(t, r.Root), badIn(t, tree.Path(r.Root)), func(string) bool { return false }, same)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, is := range added {
				name, _ := r.Rel(is.Pos.Filename)
				got = append(got, fmt.Sprintf("%s:%d", name, is.Pos.Line))
			}
			var changed []string
			for _, name := range diff.Changed() {
				if filepath.Ext(name) == ".go" {
					changed = append(changed, filepath.Join(r.Root, name))
				}
			}
			suppressions, err := r.NewSuppressions(r.ref, diff, changed, changed, nil, same)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range suppressions {
				name, _ := r.Rel(s.File)
				comment, _, _ := strings.Cut(s.Text, " ")
				got = append(got, fmt.Sprintf("%s:%d %s", name, s.Line, comment))
			}
			slices.Sort(got)
			if got := strings.Join(got, ", "); got != test.want {
				t.Errorf("new: %q, want %q", got, test.want)
			}
		})
	}
}
