package engine

import (
	"fmt"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

// Some rules range over a map, so the order of their reports differs between
// runs. That of the findings of a line does not.
func TestLineOfRulesThatRangeOverAMap(t *testing.T) {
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
		"a.go":         "package m\n\nvar e, d, c, b, a int\n",
	})
	want := []string{"a.go:3:5 local/r e", "a.go:3:8 local/r d", "a.go:3:11 local/r c", "a.go:3:14 local/r b", "a.go:3:17 local/r a"}
	for range 12 {
		if got := shownBy(t, dir, Options{}); !slices.Equal(got, want) {
			t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// shownBy returns the findings of a run in its order, which lintTree does not keep.
func shownBy(t *testing.T, dir string, o Options) []string {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	o.Dir, o.Config = dir, cfg
	res, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, is := range res.Issues {
		out = append(out, fmt.Sprintf("%s:%d:%d %s %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
	}
	return out
}

// Related information on the line of its finding is not shown as another one. A
// comparison has it, since the baseline goes on counting it as it did in the
// records that there are.
func TestRelatedInformationOnTheLineOfItsFinding(t *testing.T) {
	GoRules, IsWorker = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
		name := pass.Files[0].Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Names[0].Pos()
		pass.Report(analysis.Diagnostic{Pos: name, Message: "found", Related: []analysis.RelatedInformation{{Pos: name - token.Pos(len("var ")), Message: "declared here"}}})
		return nil, nil
	}}}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  local/r: error\n", "a.go": "package m\n\nvar a int\n"})
	cache := t.TempDir()
	for _, run := range []string{"cold", "unchanged"} {
		if got := shownBy(t, dir, Options{CacheDir: cache}); !slices.Equal(got, []string{"a.go:3:5 local/r found"}) {
			t.Errorf("%s: got %q", run, got)
		}
		if got := shownBy(t, dir, Options{CacheDir: cache, Compare: true}); !slices.Equal(got, []string{"a.go:3:1 local/r r(related information): declared here", "a.go:3:5 local/r found"}) {
			t.Errorf("%s, compared: got %q", run, got)
		}
	}
}
