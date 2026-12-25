package rulemod

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddToAnalyzers(t *testing.T) {
	const imports = "import (\n\t\"go/ast\"\n\n\t\"example.com/a\"\n\t\"golang.org/x/tools/go/analysis\"\n)\n\n"
	for name, tc := range map[string]struct{ in, want string }{
		"nothing": {
			in: "",
			want: strings.Replace(strings.Replace(emptyRules, "\t\"golang", "\t\"example.com/x/nilerr\"\n\t\"golang", 1),
				"Analyzer{}", "Analyzer{\n\tnilerr.Analyzer,\n}", 1),
		},
		"a list over lines, with comments": {
			in:   "package r\n\n" + imports + "var Analyzers = []*analysis.Analyzer{\n\ta.Analyzer, // first\n\t// last\n}\n",
			want: "package r\n\n" + strings.Replace(imports, "\t\"golang", "\t\"example.com/x/nilerr\"\n\t\"golang", 1) + "var Analyzers = []*analysis.Analyzer{\n\ta.Analyzer, // first\n\t// last\n\tnilerr.Analyzer,\n}\n",
		},
		"a list in one line": {
			in:   "package r\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{A, B}\n",
			want: "package r\n\nimport \"example.com/x/nilerr\"\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{A, B, nilerr.Analyzer}\n",
		},
		"a last element that ends with the list": {
			in:   "package r\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{A,\n\tB}\n",
			want: "package r\n\nimport \"example.com/x/nilerr\"\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{A,\n\tB, nilerr.Analyzer}\n",
		},
		"an empty list over lines": {
			in:   "package r\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{\n}\n",
			want: "package r\n\nimport \"example.com/x/nilerr\"\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = []*analysis.Analyzer{\n\tnilerr.Analyzer,\n}\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.in != "" {
				if err := os.WriteFile(filepath.Join(dir, "all.go"), []byte(tc.in), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s, err := readSource(dir)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.add("nilerr.Analyzer", "example.com/x/nilerr", "nilerr")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestListThatCannotBeAddedTo(t *testing.T) {
	for in, want := range map[string]string{
		"package r\n":                                    "no file",
		"package r\n\nvar Analyzers = all()\n":           "r.go:3: Analyzers is not written as a list",
		"package r\n\nvar Analyzers []*A\n":              "r.go:3: Analyzers is not written as a list",
		"package r\n\nvar Analyzers = []*A{0: X}\n":      "r.go:3: Analyzers is not written as a list",
		"package r\n\nvar Analyzers = append(A, B...)\n": "r.go:3: Analyzers is not written as a list",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "r.go"), []byte(in), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readSource(dir); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", in, err)
		}
	}
}
