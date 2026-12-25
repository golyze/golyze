package engine

import (
	"flag"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// complexFunc is a function with a cyclomatic complexity of 4.
const complexFunc = `package PKG

func NAME(n int) int {
	if n > 1 {
		return 1
	}
	if n > 2 {
		return 2
	}
	if n > 3 {
		return 3
	}
	return 0
}
`

func complexFile(pkg, name string) string {
	return strings.NewReplacer("PKG", pkg, "NAME", name).Replace(complexFunc)
}

// filesOf names the files of findings as lintTree returns them, each once.
func filesOf(found []string) string {
	var out []string
	for _, f := range found {
		name, _, _ := strings.Cut(f, ":")
		out = append(out, name)
	}
	return strings.Join(slices.Compact(out), " ")
}

// rulesByFile gives the file and the rule of each finding.
func rulesByFile(found []string) []string {
	var out []string
	for _, f := range found {
		name, rest, _ := strings.Cut(f, ":")
		out = append(out, name+" "+strings.Fields(rest)[1])
	}
	return out
}

func TestOverrideOptions(t *testing.T) {
	const testified = "package m\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/assert\"\n)\n\nfunc TestNAME(t *testing.T) {\n\tgot, expected := 1, 2\n\tassert.EqualValues(t, got, expected)\n}\n"
	testifyFiles := map[string]string{
		"go.mod":                   "module example.com/m\n\ngo 1.27\n\nrequire github.com/stretchr/testify v1.0.0\n\nreplace github.com/stretchr/testify => ./testify\n",
		"testify/go.mod":           "module github.com/stretchr/testify\n\ngo 1.27\n",
		"testify/assert/assert.go": "package assert\n\ntype TestingT interface{ Errorf(string, ...any) }\n\nfunc EqualValues(t TestingT, expected, actual any, msg ...any) bool { return true }\n",
		"a_test.go":                strings.Replace(testified, "NAME", "A", 1),
		"b_test.go":                strings.Replace(testified, "NAME", "B", 1),
	}
	const twice = "package m\n\nfunc F(s string) bool { return s == \"again\" || s != \"again\" }\n"
	numbers := func(name string) string {
		return "package m\n\nfunc " + name + "(n int) bool {\n\tif n > 1234 {\n\t\treturn true\n\t}\n\treturn false\n}\n"
	}
	complexity := map[string]string{"a.go": complexFile("m", "a"), "b.go": complexFile("m", "b"), "c.go": complexFile("m", "c")}
	for name, tc := range map[string]struct {
		yaml, want string
		files      map[string]string
	}{
		"three sets of options": {
			yaml: `rules:
  gocyclo/high-complexity: { level: error, options: { min-complexity: 2 } }
overrides:
  - files: ["b.go"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: 30 } }
  - files: ["c.go"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: 3 } }
`,
			files: complexity, want: "a.go c.go",
		},
		"the last override wins": {
			yaml: `overrides:
  - files: ["*.go"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: 2 } }
  - files: ["b.go"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: 30 } }
  - files: ["c.go"]
    rules:
      gocyclo/high-complexity: error
`,
			files: complexity, want: "a.go",
		},
		"off in a file": {
			yaml: `rules:
  gocyclo/high-complexity: { level: error, options: { min-complexity: 2 } }
overrides:
  - files: ["b.go"]
    rules:
      gocyclo/high-complexity: off
`,
			files: complexity, want: "a.go c.go",
		},
		"a rule that sees the whole package": {
			yaml: `rules:
  goconst/repeated-string: { level: error, options: { min-occurrences: 10 } }
overrides:
  - files: ["b.go"]
    rules:
      goconst/repeated-string: { level: error, options: { min-occurrences: 3 } }
`,
			files: map[string]string{"a.go": twice, "b.go": strings.Replace(twice, "F(", "G(", 1)}, want: "b.go",
		},
		// The option that keeps 1234 from being reported is mnd/argument's.
		"off keeps a setting that rules share": {
			yaml: `rules:
  mnd/argument: { level: error, options: { ignored-numbers: ["1234"] } }
  mnd/condition: error
overrides:
  - files: ["b.go"]
    rules:
      mnd/argument: off
`,
			files: map[string]string{"a.go": numbers("A"), "b.go": numbers("B")}, want: "",
		},
		"a level resets a setting that rules share": {
			yaml: `rules:
  mnd/argument: { level: error, options: { ignored-numbers: ["1234"] } }
  mnd/condition: error
overrides:
  - files: ["b.go"]
    rules:
      mnd/argument: warning
`,
			files: map[string]string{"a.go": numbers("A"), "b.go": numbers("B")}, want: "b.go",
		},
		"a shared setting stays in the files of the override": {
			yaml: `rules:
  mnd/condition: error
overrides:
  - files: ["b.go"]
    rules:
      mnd/argument: { level: error, options: { ignored-numbers: ["1234"] } }
`,
			files: map[string]string{"a.go": numbers("A"), "b.go": numbers("B")}, want: "a.go",
		},
		// testifylint reports each call for one check only, and here the
		// pattern of expected-actual decides for which.
		"an option that decides the findings of another rule": {
			yaml: `rules:
  testifylint/equal-values: error
  testifylint/expected-actual: error
overrides:
  - files: ["b_test.go"]
    rules:
      testifylint/expected-actual: { level: error, options: { pattern: "^golden$" } }
`,
			files: testifyFiles, want: "a_test.go testifylint/expected-actual b_test.go testifylint/equal-values",
		},
		"a level that decides the findings of another rule": {
			yaml: `rules:
  testifylint/equal-values: error
  testifylint/expected-actual: { level: error, options: { pattern: "^golden$" } }
overrides:
  - files: ["b_test.go"]
    rules:
      testifylint/expected-actual: error
`,
			files: testifyFiles, want: "a_test.go testifylint/equal-values b_test.go testifylint/expected-actual",
		},
		// The finding is in q/q.go by name, but package p did not run with
		// the options of that file.
		"a line directive to a file of another package": {
			yaml: `rules:
  local/no-call: error
overrides:
  - files: ["q/**"]
    rules:
      local/no-call: { level: error, options: { functions: [os.Getenv] } }
`,
			files: map[string]string{
				".golyze/rules/no-call.yaml": noCallRule,
				"p/p.go":                     "package p\n\nimport \"time\"\n\n//line ../q/q.go:50\nvar _ = time.Now()\n",
				"q/q.go":                     "package q\n\nimport \"time\"\n\nvar _ = time.Now()\n",
			},
			want: "q/q.go",
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": tc.yaml})
			writeTree(t, dir, tc.files)
			got, _ := lintTree(t, dir, "")
			found := filesOf(got)
			if strings.Contains(tc.want, "/equal-values") {
				found = strings.Join(rulesByFile(got), " ")
			}
			if found != tc.want {
				t.Errorf("got %q, want findings in %q", got, tc.want)
			}
		})
	}
}

// TestOverrideOptionsCached changes only the options under overrides, and
// then only a dependency, and compares runs with the cache to runs on an
// empty one.
func TestOverrideOptionsCached(t *testing.T) {
	yaml := func(limit string) string {
		return `rules:
  gocyclo/high-complexity: { level: error, options: { min-complexity: 30 } }
overrides:
  - files: ["b.go", "dep/b.go"]
    rules:
      gocyclo/high-complexity: { level: error, options: { min-complexity: ` + limit + ` } }
`
	}
	dir, cache := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": yaml("30"),
		"a.go":        strings.Replace(complexFile("m", "a"), "\n", "\n\nimport _ \"example.com/m/dep\"\n", 1),
		"b.go":        complexFile("m", "b"),
		"dep/a.go":    complexFile("dep", "a"),
		"dep/b.go":    complexFile("dep", "b"),
	})
	check := func(step, want string) {
		t.Helper()
		for range 2 {
			got, _ := cachetest.Check(t, step, cache, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) })
			if filesOf(got) != want {
				t.Errorf("%s: got %q, want findings in %q", step, got, want)
			}
		}
	}
	check("none", "")
	writeTree(t, dir, map[string]string{"golyze.yaml": yaml("2")})
	check("other options", "b.go dep/b.go")
	writeTree(t, dir, map[string]string{"dep/a.go": complexFile("dep", "a") + "\nfunc Added() {}\n"})
	check("edited dependency", "b.go dep/b.go")
	writeTree(t, dir, map[string]string{"golyze.yaml": yaml("30")})
	check("first options again", "")
}

func TestOverrideOptionErrors(t *testing.T) {
	rule := &analysis.Analyzer{Name: "go-rule", Doc: "go-rule", Run: func(*analysis.Pass) (any, error) { return nil, nil }}
	rule.Flags.Init("go-rule", flag.ContinueOnError)
	rule.Flags.Int("max", 3, "")
	rule.Flags.String("names", "", "")
	GoRules = []*analysis.Analyzer{rule}
	t.Cleanup(func() { GoRules = nil })
	for name, tc := range map[string]struct {
		rule, override string // the values of the rule id
		id             string
		want           string // the error after the place, "" for none
	}{
		"unknown option":           {id: "gocyclo/high-complexity", rule: "error", override: "{ level: error, options: { no-such-option: 2 } }", want: `:5: gocyclo/high-complexity: unknown option "no-such-option" (have min-complexity)`},
		"unknown option, no rules": {id: "gocyclo/high-complexity", override: "{ level: error, options: { no-such-option: 2 } }", want: `:5: gocyclo/high-complexity: unknown option "no-such-option" (have min-complexity)`},
		"unknown option, off":      {id: "gocyclo/high-complexity", rule: "error", override: "{ level: off, options: { no-such-option: 2 } }", want: `:5: gocyclo/high-complexity: unknown option "no-such-option" (have min-complexity)`},
		"wrong type":               {id: "gocyclo/high-complexity", rule: "error", override: "{ level: error, options: { min-complexity: x } }", want: `:5: gocyclo/high-complexity: option "min-complexity": want an integer`},
		"Go rule, unknown option":  {id: "local/go-rule", rule: "error", override: "{ level: error, options: { min: 2 } }", want: `:5: local/go-rule: unknown option "min" (have max, names)`},

		"Go rule, list":            {id: "local/go-rule", override: "{ level: error, options: { names: [a, b] } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a list`},
		"Go rule, map":             {id: "local/go-rule", override: "{ level: error, options: { names: { a: b } } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a map`},
		"Go rule, map by number":   {id: "local/go-rule", override: "{ level: error, options: { names: { 1: b } } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a map`},
		"Go rule, null":            {id: "local/go-rule", override: "{ level: error, options: { names: null } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not null`},
		"Go rule, null for an int": {id: "local/go-rule", override: "{ level: error, options: { max: null } }", want: `:5: local/go-rule: option "max": want a string, a number or a boolean, not null`},

		"Go rule":                       {id: "local/go-rule", rule: "error", override: "{ level: error, options: { max: 2 } }", want: `local/go-rule: the option "max" cannot differ between files`},
		"Go rule, level only":           {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "warning", want: `local/go-rule: the option "max" cannot differ between files`},
		"Go rule, same options":         {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "{ level: warning, options: { max: 2 } }"},
		"Go rule, default":              {id: "local/go-rule", rule: "{ level: error, options: { max: 3 } }", override: "warning"},
		"Go rule, off":                  {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "off"},
		"Go rule, on in some files":     {id: "local/go-rule", rule: "off", override: "{ level: error, options: { max: 2 } }"},
		"facts depend on the option":    {id: "govet/printf", rule: "error", override: "{ level: error, options: { funcs: [example.com/m.F] } }", want: `govet/printf: the option "funcs" cannot differ between files`},
		"facts depend on one option":    {id: "exhaustive/non-exhaustive", rule: "error", override: "{ level: error, options: { package-scope-only: true } }", want: `exhaustive/non-exhaustive: the option "package-scope-only" cannot differ between files`},
		"facts do not depend on others": {id: "exhaustive/non-exhaustive", rule: "error", override: "{ level: error, options: { default-signifies-exhaustive: true } }"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			rules := "rules:\n  # none\n"
			if tc.rule != "" {
				rules = "rules:\n  " + tc.id + ": " + tc.rule + "\n"
			}
			path := filepath.Join(dir, "golyze.yaml")
			writeTree(t, dir, map[string]string{"golyze.yaml": rules + "overrides:\n  - { files: [b.go], rules: {\n      " + tc.id + ": " + tc.override + " } }\n"})
			c, err := config.Load(path, Presets)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Checks(c)
			got := ""
			if err != nil {
				got = strings.TrimPrefix(err.Error(), path)
			}
			if tc.want == "" && got != "" || !strings.HasPrefix(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestOverrideSuppressionReason checks an option that the engine reads and no
// analyzer does.
func TestOverrideSuppressionReason(t *testing.T) {
	useIdentRules(t)
	dir := t.TempDir()
	const file = "package m\n\n//golyze:ignore local/bad because\nvar NAME = bad\n"
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": `rules:
  local/bad: error
  golyze/suppression-reason: { level: error, options: { pattern: "^because$" } }
overrides:
  - files: ["b.go"]
    rules:
      golyze/suppression-reason: { level: error, options: { pattern: "#[0-9]+" } }
  - files: ["c.go"]
    rules:
      golyze/suppression-reason: error
`,
		"bad.go": "package m\n\nvar bad = 1\n",
		"a.go":   strings.Replace(file, "NAME", "a", 1),
		"b.go":   strings.Replace(file, "NAME", "b", 1),
		"c.go":   strings.Replace(file, "NAME", "c", 1),
	})
	got, _ := lintTree(t, dir, "")
	got = slices.DeleteFunc(got, func(s string) bool { return !strings.Contains(s, "golyze/") })
	want := []string{`b.go:3:1 golyze/suppression-reason the reason "because" does not match the pattern "#[0-9]+"`}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
