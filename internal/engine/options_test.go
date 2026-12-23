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

// testOptions are options that change the findings in testdata/options. The
// linters are the ones that keep more than a variable an analyzer reads:
// analyzers that compile their options on first use, flags that add to what
// they hold, and state kept from one package to the next.
func testOptions() map[string]map[string]any {
	return map[string]map[string]any{
		"depguard/import-not-allowed":          {"rules": map[string]any{"main": map[string]any{"deny": []any{map[string]any{"pkg": "net/http", "desc": "no"}}}}},
		"dupword/duplicate-word":               {"keywords": []any{"foo"}},
		"errorlint/comparison":                 {"allowed-errors": []any{map[string]any{"err": "io.EOF", "fun": "example.com/dep.Read"}}},
		"exhaustruct/missing-struct-fields":    {"exclude": []any{".*point2?$"}},
		"funcorder/constructor":                {"alphabetical": true},
		"gocritic/captLocal":                   {"paramsOnly": false},
		"godoclint/max-len":                    {"length": 200},
		"gomoddirectives/go-mod-directive":     {"replace-local": true},
		"gomodguard/blocked-import":            {"blocked": map[string]any{"modules": []any{map[string]any{"example.com/dep": map[string]any{"reason": "no"}}}}},
		"gosec/G101":                           {"config": map[string]any{"G101": map[string]any{"pattern": "nothing"}}},
		"gosec/G401":                           {"severity": "high"},
		"govet/printf":                         {"funcs": []any{"example.com/dep.Reportf"}},
		"importas/import-alias":                {"alias": []any{map[string]any{"pkg": "os", "alias": "goos"}}, "no-unaliased": true},
		"ireturn/returns-interface":            {"allow": []any{"stringer"}},
		"local/go-rule":                        {"names": "goRuleOther"},
		"local/no-call":                        {"functions": []any{"os.Getenv"}},
		"loggercheck/slog":                     {"require-string-key": true},
		"misspell/misspelling":                 {"locale": "US"},
		"musttag/missing-tag":                  {"functions": []any{map[string]any{"name": "example.com/dep.Encode", "tag": "enc", "arg-pos": 0}}},
		"nilnil/nil-nil-return":                {"checked-types": []any{"map"}},
		"predeclared/shadows-predeclared":      {"ignore": []any{"new"}},
		"revive/argument-limit":                {"arguments": []any{1}},
		"tagliatelle/tag-case":                 {"case": map[string]any{"rules": map[string]any{"json": "snake"}}},
		"wrapcheck/unwrapped-error":            {"ignore-sigs": []any{"dep.Read("}},
		"wsl_v5/whitespace":                    {"default": "none"},
		"errcheck/unchecked-error":             {"exclude-functions": []any{"example.com/dep.Close"}},
		"unqueryvet/select-star":               {"allowed-patterns": []any{"USERS"}},
		"forbidigo/forbidden-identifier":       {"forbid": []any{"^os.Getenv$"}},
		"reassign/reassigned-package-variable": {"patterns": []any{"nothing"}},
		"recvcheck/mixed-receivers":            {"exclusions": []any{"*.*"}},
		"tagalign/tag-alignment":               {"align": false, "sort": false},
		"rowserrcheck/unchecked-rows-err":      {"packages": []any{"example.com/dep"}},
		"canonicalheader/non-canonical-header": {"exclusions": []any{"x-foo"}},
		"testpackage/external-test-package":    {"allow-packages": []any{"m"}},
		"maintidx/low-maintainability":         {"under": 100},
		"cyclop/high-complexity":               {"max-complexity": 1},
		"errchkjson/unchecked-json-error":      {"check-error-free-encoding": true},
		"decorder/dec-order":                   {"dec-order": []any{"const", "type"}},
		"exhaustive/non-exhaustive":            {"ignore-constants": []any{"example.com/m.Green"}},
		"goconst/repeated-string":              {"min-occurrences": 2, "min-len": 1},
		"govet/shadow":                         {"strict": true, "ignore-names": []any{"kept"}},
		"staticcheck/SA1019":                   {"ignore-symbols": []any{"strings.Title", "example.com/dep"}},
		"noctx/missing-context":                {"ignore-functions": []any{"net/http.NewRequest"}},
		"gosec/G115":                           {"ignore-conversions": []any{"int -> int32"}},
		"staticcheck/ST1003":                   {"initialisms": []any{"LONG"}},
	}
}

// useOptionsModule prepares linting testdata/options with a configuration,
// given as in golyze.yaml, and returns the findings by rule.
func useOptionsModule(t *testing.T) func(cfg map[string]any) map[string][]string {
	// In the source tree, because godoclint skips files outside the directory
	// the process starts in, and gomoddirectives other modules than the
	// working directory's.
	module, err := filepath.Abs(filepath.Join("testdata", "options"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(module)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{".golyze/rules/no-call.yaml": noCallRule})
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
		writeTree(t, dir, map[string]string{"golyze.yaml": string(data)})
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
			// The migration of exclusions relies on it.
			if c, err := linters.Lookup(is.Rule); err != nil || !strings.HasPrefix(is.Text, c.TextPrefix()) {
				t.Errorf("%s: %q does not start with the check's prefix (%v)", is.Rule, is.Text, err)
			}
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
	files := []any{"**/m.go", "**/go.mod"}
	in := func(found []string, listed bool) []string {
		var out []string
		for _, f := range found {
			name, _, _ := strings.Cut(f, ":")
			if slices.Contains([]string{"m.go", "go.mod"}, name) == listed {
				out = append(out, f)
			}
		}
		return out
	}
	for id := range options {
		if id == "gomoddirectives/go-mod-directive" || id == "testpackage/external-test-package" {
			continue // one file only
		}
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

const noCallRule = `options:
  functions: { type: "[]string", default: [time.Now] }
message: "Do not call {f}."
hint: Use the clock.
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
`

// TestLocalOptionDeclarations checks that the options of the repository's own
// rules are declared like those of the built-in ones.
func TestLocalOptionDeclarations(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"golyze.yaml":                "rules:\n  local/no-call: error\n",
		".golyze/rules/no-call.yaml": noCallRule,
	})
	rule := &analysis.Analyzer{Name: "go-rule", Doc: "go-rule", Run: func(*analysis.Pass) (any, error) { return nil, nil }}
	rule.Flags.Int("max", 3, "")
	GoRules = []*analysis.Analyzer{rule}
	t.Cleanup(func() { GoRules = nil })
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
	if want := []string{"local/go-rule max int 3", "local/no-call functions []string [time.Now]"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
