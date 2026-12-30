package engine

import (
	"flag"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
)

// testOptions are options that change the findings in testdata/options, of
// each way options are kept: flags of an analyzer, variables, and settings that
// the analyzers of a linter share.
func testOptions() map[string]map[string]any {
	return map[string]map[string]any{
		"govet/printf":         {"funcs": []any{"example.com/dep.Reportf"}},
		"govet/shadow":         {"strict": true, "ignore-names": []any{"kept"}},
		"govet/unusedresult":   {"funcs": []any{"example.com/dep.Close"}},
		"local/go-rule":        {"names": "goRuleOther"},
		"staticcheck/SA1019":   {"ignore-symbols": []any{"strings.Title", "example.com/dep"}},
		"staticcheck/ST1001":   {"dot-import-whitelist": []any{"math"}},
		"staticcheck/ST1003":   {"initialisms": []any{"LONG"}},
		"staticcheck/ST1013":   {"http-status-code-whitelist": []any{}},
		"unused/unused-object": {"field-writes-are-uses": false},
	}
}

// useOptionsModule prepares linting testdata/options with a configuration,
// given as in .golyze.yaml, and returns the findings by rule.
func useOptionsModule(t *testing.T) func(cfg map[string]any) map[string][]string {
	module, err := filepath.Abs(filepath.Join("testdata", "options"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	names := "goRuleFunc"
	rule := &analysis.Analyzer{Name: "go-rule", Doc: "go-rule", Run: func(pass *analysis.Pass) (any, error) {
		for name := range strings.SplitSeq(names, ",") {
			if obj := pass.Pkg.Scope().Lookup(name); obj != nil {
				pass.Reportf(obj.Pos(), "%s", name)
			}
		}
		return nil, nil
	}}
	rule.Flags.Init("go-rule", flag.ContinueOnError)
	rule.Flags.StringVar(&names, "names", names, "functions to report")
	GoRules = []*analysis.Analyzer{rule}
	t.Cleanup(func() { GoRules = nil })

	return func(content map[string]any) map[string][]string {
		t.Helper()
		data, err := yaml.Marshal(content)
		if err != nil {
			t.Fatal(err)
		}
		writeTree(t, dir, map[string]string{".golyze.yaml": string(data)})
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: module, Patterns: []string{"./..."}, Config: cfg})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, is := range res.Issues {
			out[is.Rule] = append(out[is.Rule], fmt.Sprintf("%s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Text))
		}
		for _, found := range out {
			slices.Sort(found)
		}
		return out
	}
}

// ruleValues turns rules on, with or without the options given for them.
func ruleValues(options map[string]map[string]any, with bool) map[string]any {
	rules := map[string]any{}
	for id, o := range options {
		r := map[string]any{"level": "error"}
		if with {
			r["options"] = o
		}
		rules[id] = r
	}
	return rules
}

// TestOptionsStayInTheirRun lints a module with the default options, with
// others, and with the defaults again.
func TestOptionsStayInTheirRun(t *testing.T) {
	options := testOptions()
	lint := useOptionsModule(t)
	without := map[string]any{"rules": ruleValues(options, false)}
	before, other, after := lint(without), lint(map[string]any{"rules": ruleValues(options, true)}), lint(without)
	for _, id := range slices.Sorted(maps.Keys(options)) {
		if slices.Equal(before[id], other[id]) {
			t.Errorf("%s: %v change nothing, so the test shows nothing: %q", id, options[id], before[id])
		}
		if !slices.Equal(before[id], after[id]) {
			t.Errorf("%s: got %q after a run with options, want %q", id, after[id], before[id])
		}
	}
}

// TestOptionsFollowFiles lints a module with other options in some of its
// files, and compares each file with the runs that have one set of options
// everywhere. The rules of every linter whose options can differ take part.
func TestOptionsFollowFiles(t *testing.T) {
	options := testOptions()
	lint := useOptionsModule(t)
	for _, id := range []string{"govet/printf", "local/go-rule"} {
		delete(options, id) // refused, see TestUniformOptions
	}
	plain, changed := ruleValues(options, false), ruleValues(options, true)
	before, other := lint(map[string]any{"rules": plain}), lint(map[string]any{"rules": changed})
	files := []any{"**/m.go"}
	in := func(found []string, listed bool) []string {
		var out []string
		for _, f := range found {
			name, _, _ := strings.Cut(f, ":")
			if (name == "m.go") == listed {
				out = append(out, f)
			}
		}
		return out
	}
	for id := range options {
		for _, listed := range []bool{true, false} {
			if slices.Equal(in(before[id], listed), in(other[id], listed)) {
				t.Errorf("%s: the options change nothing in the files listed (%v), so the test shows nothing", id, listed)
			}
		}
	}
	for _, tc := range []struct {
		name           string
		config         map[string]any
		listed, others map[string][]string
	}{
		{"options in an override", map[string]any{
			"rules": plain, "overrides": []any{map[string]any{"files": files, "rules": changed}},
		}, other, before},
		{"only a level in an override", map[string]any{
			"rules": changed, "overrides": []any{map[string]any{"files": files, "rules": plain}},
		}, before, other},
	} {
		got := lint(tc.config)
		for _, id := range slices.Sorted(maps.Keys(options)) {
			want := append(in(tc.listed[id], true), in(tc.others[id], false)...)
			slices.Sort(want)
			if !slices.Equal(got[id], want) {
				t.Errorf("%s: %s: got %q, want %q", tc.name, id, got[id], want)
			}
		}
	}
}

// TestLocalOptionDeclarations checks that the options of the repository's own
// rules are declared like those of the built-in ones.
func TestLocalOptionDeclarations(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{".golyze.yaml": "rules:\n  local/go-rule: error\n"})
	rule := &analysis.Analyzer{Name: "go-rule", Doc: "go-rule", Run: func(*analysis.Pass) (any, error) { return nil, nil }}
	rule.Flags.Int("max", 3, "")
	rule.Flags.Bool("strict", false, "")
	GoRules = []*analysis.Analyzer{rule}
	t.Cleanup(func() { GoRules = nil })
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Checks(cfg); err != nil {
		t.Fatal(err)
	}
	var got []string
	var checks []*linters.Check
	for _, l := range linters.Named("local") {
		checks = append(checks, l.Checks...)
	}
	for _, c := range checks {
		for _, o := range c.Options() {
			got = append(got, fmt.Sprint(c.ID(), " ", o.Name, " ", o.Type, " ", o.Default))
		}
	}
	slices.Sort(got)
	if want := []string{"local/go-rule max int 3", "local/go-rule strict bool false"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	err = checks[0].Linter.Configure(map[string]map[string]any{checks[0].Name: {"strict": "yes"}})
	if want := `local/go-rule: option "strict": want true or false`; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

func TestFixImportsOption(t *testing.T) {
	for from, want := range map[string]string{
		"github.com/catenacyber/perfsprint/analyzer (github.com/catenacyber/perfsprint@v0.10.1)": "false",
		"example.com/shop/rules": "true",
	} {
		a := &analysis.Analyzer{Name: "perfsprint"}
		on := a.Flags.Bool("fiximports", true, "fix the imports")
		leaveImports(a, from)
		if f := a.Flags.Lookup("fiximports"); fmt.Sprint(*on) != want || f.DefValue != want {
			t.Errorf("%s: %v by default %s, want %s", from, *on, f.DefValue, want)
		}
	}
}
