package engine

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
)

// Some rules range over a map, so the order of their reports differs between
// runs. The findings that golyze keeps do not.
func TestLineChoiceOfRulesThatRangeOverAMap(t *testing.T) {
	GoRules, IsWorker = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		names := map[string]token.Pos{}
		ast.Inspect(pass.Files[0], func(n ast.Node) bool {
			if v, ok := n.(*ast.ValueSpec); ok {
				for _, name := range v.Names {
					names[name.Name] = name.Pos()
				}
			}
			return true
		})
		for name, pos := range names {
			pass.Reportf(pos, "%s", name)
		}
		return nil, nil
	}}}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/r: error\n",
		"a.go":         "package m\n\nvar a, b, c, d, e int\n\nvar f, g, h, i, j int\n",
	})
	want := []string{"a.go:3:5 local/r a", "a.go:5:5 local/r f"}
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
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  local/r: error\n", "a.go": "package m\n\nvar a int\n"})
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, []string{"a.go:3:5 local/r found"}) {
		t.Errorf("got %q", got)
	}
}
