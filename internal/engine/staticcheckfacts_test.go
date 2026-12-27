package engine

import (
	"go/ast"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/facts/deprecated"
	"honnef.co/go/tools/analysis/facts/purity"
)

// TestGoRuleWithFactsOfStaticcheck runs a rule that takes the results of
// staticcheck's analyzers of facts as upstream documents them, and empties
// them, beside the built-in checks that read the same facts.
func TestGoRuleWithFactsOfStaticcheck(t *testing.T) {
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	GoRules, IsWorker = []*analysis.Analyzer{{
		Name: "uses", Doc: "uses", Requires: []*analysis.Analyzer{deprecated.Analyzer, purity.Analyzer},
		Run: func(pass *analysis.Pass) (any, error) {
			depr := pass.ResultOf[deprecated.Analyzer].(deprecated.Result)
			pure := pass.ResultOf[purity.Analyzer].(purity.Result)
			for _, f := range pass.Files {
				ast.Inspect(f, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					fn := typeutil.StaticCallee(pass.TypesInfo, call)
					if d := depr.Objects[fn]; d != nil {
						pass.Reportf(call.Rparen, "%s is deprecated: %s", fn.Name(), d.Msg)
					}
					if pure[fn] != nil && !code.MayHaveSideEffects(pass, call, pure) {
						pass.Reportf(call.Rparen, "%s is pure", fn.Name())
					}
					return true
				})
			}
			for _, imp := range pass.Pkg.Imports() {
				if d := depr.Packages[imp]; d != nil {
					pass.Reportf(pass.Files[0].Name.Pos(), "%s is deprecated: %s", imp.Name(), d.Msg)
				}
			}
			clear(depr.Objects)
			clear(depr.Packages)
			clear(map[*types.Func]*purity.IsPure(pure))
			return nil, nil
		},
	}}, true
	dir, cacheDir := t.TempDir(), t.TempDir()
	const (
		b0 = "// Package b is old.\npackage b\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n\n// New is new.\nfunc New() {}\n\n// Sum adds.\nfunc Sum(x, y int) int { return x + y }\n"
		b1 = "// Package b is old.\n//\n// Deprecated: use c.\npackage b\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}\n\n// New is new.\n//\n// Deprecated: use Newer.\nfunc New() {}\n\n// Sum adds.\nfunc Sum(x, y int) int { println(); return x + y }\n"
	)
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  local/uses: error\n  staticcheck/SA1019: error\n  staticcheck/SA4017: error\n",
		"a/a.go":       "package a\n\nimport \"example.com/m/b\"\n\nfunc A() {\n\tb.Old(\n\t)\n\tb.New(\n\t)\n\tb.Sum(1, 2,\n\t)\n}\n",
	})
	for _, step := range []struct {
		b    string
		want []string
	}{
		{b0, []string{
			"a/a.go:10:2 staticcheck/SA4017 SA4017: Sum doesn't have side effects and its return value is ignored",
			"a/a.go:11:2 local/uses Sum is pure",
			"a/a.go:6:2 staticcheck/SA1019 SA1019: example.com/m/b.Old is deprecated: use New. ",
			"a/a.go:7:2 local/uses Old is deprecated: use New. ",
		}},
		{b1, []string{
			"a/a.go:1:9 local/uses b is deprecated: use c. ",
			"a/a.go:3:8 staticcheck/SA1019 SA1019: example.com/m/b is deprecated: use c. ",
			"a/a.go:6:2 staticcheck/SA1019 SA1019: example.com/m/b.Old is deprecated: use New. ",
			"a/a.go:7:2 local/uses Old is deprecated: use New. ",
			"a/a.go:8:2 staticcheck/SA1019 SA1019: example.com/m/b.New is deprecated: use Newer. ",
			"a/a.go:9:2 local/uses New is deprecated: use Newer. ",
		}},
	} {
		writeTree(t, dir, map[string]string{"b/b.go": step.b})
		got, _ := lintTree(t, dir, cacheDir)
		if !slices.Equal(got, step.want) {
			t.Errorf("findings: %q, want %q", got, step.want)
		}
	}
}
