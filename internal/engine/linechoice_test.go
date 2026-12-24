package engine

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
)

// Some linters range over a map, so the order of their reports differs between
// runs. The findings that golyze keeps do not.
func TestLineChoiceOfLintersThatRangeOverAMap(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  wsl/whitespace: error\n  tagliatelle/tag-case: error\n  varnamelen/short-variable-name: error\n",
		"tag.go":      "package m\n\ntype T struct {\n\tFieldName string `json:\"field_name\" yaml:\"field_name\"`\n}\n",
		"wsl.go":      "package m\n\nfunc F(list []int) {\n\tprintln()\n\n\tfirst := 1\n\tsecond := 2\n\tfor range list {\n\n\t\tprintln(first, second)\n\t}\n}\n",
		"var.go":      "package m\n\nfunc G(m map[string]string) string {\n\tvs, ok := m[\"\"]\n\n\tprintln()\n\tprintln()\n\tprintln()\n\tprintln()\n\tprintln()\n\tprintln()\n\n\tif !ok {\n\t\treturn \"\"\n\t}\n\n\treturn vs\n}\n",
	})
	want := []string{
		"tag.go:4:19 tagliatelle/tag-case json(camel): got 'field_name' want 'fieldName'",
		"var.go:4:2 varnamelen/short-variable-name variable name 'ok' is too short for the scope of its usage",
		"wsl.go:8:2 wsl/whitespace only one cuddle assignment allowed before range statement",
	}
	for range 12 {
		if got, _ := lintTree(t, dir, ""); !slices.Equal(got, want) {
			t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// Related information becomes a finding of its own, and does not take the line
// of the finding that it belongs to.
func TestLineChoiceWithRelatedInformation(t *testing.T) {
	GoRules, IsWorker = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		name := pass.Files[0].Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Names[0].Pos()
		pass.Report(analysis.Diagnostic{Pos: name, Message: "found", Related: []analysis.RelatedInformation{{Pos: name - token.Pos(len("var ")), Message: "declared here"}}})
		return nil, nil
	}}}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": "rules:\n  local/r: error\n", "a.go": "package m\n\nvar a int\n"})
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, []string{"a.go:3:5 local/r found"}) {
		t.Errorf("got %q", got)
	}
}
