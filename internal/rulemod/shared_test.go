package rulemod

import (
	"path/filepath"
	"strings"
	"testing"
)

// A second analyzer with the name of one in a shared list would end every run.
func TestAddWhatASharedListHas(t *testing.T) {
	proxy(t)
	const (
		plain  = "var Analyzers = shared.Analyzers"
		beside = "import \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers = append([]*analysis.Analyzer{}, shared.Analyzers...)"
		one    = "example.com/lints/one"
		hidden = "example.com/lints/hidden"
		taken  = "local/one_rule is already a rule: shared.Analyzers has it"
	)
	for name, tc := range map[string]struct {
		rules, shared string
		imports       []string
		queries       []string
		added         string // the expressions
		refused       []string
	}{
		"the list": {
			rules: plain, imports: []string{one}, shared: "var Analyzers = []*analysis.Analyzer{one.Analyzer}",
			queries: []string{one}, refused: []string{taken},
		},
		"another version, and others with it": {
			rules: plain, imports: []string{one}, shared: "var Analyzers = []*analysis.Analyzer{one.Analyzer}",
			queries: []string{"example.com/lints/made", one + "@v1.0.0", "example.com/lints/both"}, added: "made.NewAnalyzer() both.Analyzer", refused: []string{taken},
		},
		"beside a list": {
			rules: beside, imports: []string{one}, shared: "var Analyzers = []*analysis.Analyzer{one.Analyzer}",
			queries: []string{one}, refused: []string{taken},
		},
		"another analyzer with the name": {
			rules: plain, shared: "var Analyzers = []*analysis.Analyzer{{Name: \"one_rule\", Doc: \"d\"}}",
			queries: []string{one}, refused: []string{taken},
		},
		"a list of lists, and an analyzer with settings": {
			rules: plain, imports: []string{one}, shared: "var Analyzers = append(own(), set(one.Analyzer))\n\nfunc own() []*analysis.Analyzer { return nil }\n\nfunc set(a *analysis.Analyzer) *analysis.Analyzer { return a }",
			queries: []string{one}, refused: []string{taken},
		},
		"the same analyzer, whose name the source does not show": {
			rules: plain, imports: []string{hidden}, shared: "var Analyzers = []*analysis.Analyzer{hidden.Analyzer}",
			queries: []string{hidden, one}, added: "one.Analyzer", refused: []string{"shared.Analyzers already has hidden.Analyzer"},
		},
		"a list that code picks from": {
			rules: plain, imports: []string{one}, shared: "var Analyzers = without(\"one_rule\", one.Analyzer)\n\nfunc without(name string, all ...*analysis.Analyzer) (out []*analysis.Analyzer) {\n\tfor _, a := range all {\n\t\tif a.Name != name {\n\t\t\tout = append(out, a)\n\t\t}\n\t}\n\treturn out\n}",
			queries: []string{one}, added: "one.Analyzer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "rules")
			shared := "package shared\n\nimport \"golang.org/x/tools/go/analysis\"\n"
			for _, path := range tc.imports {
				shared += "import \"" + path + "\"\n"
			}
			write(t, dir, map[string]string{
				"go.mod":           "module example.com/m/rules\n\ngo 1.26\n\nrequire (\n\texample.com/lints v1.1.0\n\tgolang.org/x/tools v0.54.0\n)\n",
				"shared/shared.go": shared + "\n" + tc.shared + "\n\nfunc init() { panic(\"it ran\") }\n",
				"rules.go":         "package rules\n\nimport \"example.com/m/rules/shared\"\n" + tc.rules + "\n",
			})
			goIn(t, dir, "mod", "tidy")
			change, added, refused, err := Add(Module{Dir: dir}, tc.queries, nil)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, a := range added {
				got = append(got, a.Expr)
			}
			if strings.Join(got, " ") != tc.added || (change == nil) != (tc.added == "") {
				t.Errorf("added %q, want %q", got, tc.added)
			}
			if len(refused) != len(tc.refused) {
				t.Fatalf("refused %v, want %q", refused, tc.refused)
			}
			for i, want := range tc.refused {
				if refused[i].Err.Error() != want {
					t.Errorf("refused with %q, want %q", refused[i].Err, want)
				}
			}
		})
	}
}
