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

// abcFile is a file of package pkg with a function that staticcheck/ST1003
// reports while ABC is one of its initialisms.
func abcFile(pkg, name string) string {
	return "package " + pkg + "\n\nfunc " + name + "Abc() {}\n"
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

func TestOverrideOptions(t *testing.T) {
	named := map[string]string{"a.go": abcFile("m", "a"), "b.go": abcFile("m", "b"), "c.go": abcFile("m", "c")}
	const unread = "package m\n\ntype T struct{ n int }\n\nfunc F(t *T) { t.n = 1 }\n"
	for name, tc := range map[string]struct {
		yaml, want string
		files      map[string]string
	}{
		"three sets of options": {
			yaml: `rules:
  staticcheck/ST1003: { level: error, options: { initialisms: [ABC] } }
overrides:
  - files: ["b.go"]
    rules:
      staticcheck/ST1003: { level: error, options: { initialisms: [QQ] } }
  - files: ["c.go"]
    rules:
      staticcheck/ST1003: { level: error, options: { initialisms: [ABC, QQ] } }
`,
			files: named, want: "a.go c.go",
		},
		"the last override wins": {
			yaml: `overrides:
  - files: ["*.go"]
    rules:
      staticcheck/ST1003: { level: error, options: { initialisms: [ABC] } }
  - files: ["b.go"]
    rules:
      staticcheck/ST1003: { level: error, options: { initialisms: [QQ] } }
  - files: ["c.go"]
    rules:
      staticcheck/ST1003: error
`,
			files: named, want: "a.go",
		},
		"off in a file": {
			yaml: `rules:
  staticcheck/ST1003: { level: error, options: { initialisms: [ABC] } }
overrides:
  - files: ["b.go"]
    rules:
      staticcheck/ST1003: off
`,
			files: named, want: "a.go c.go",
		},
		"a rule that sees the whole package": {
			yaml: `rules:
  unused/unused-object: error
overrides:
  - files: ["b.go"]
    rules:
      unused/unused-object: { level: error, options: { field-writes-are-uses: false } }
`,
			files: map[string]string{"a.go": unread, "b.go": strings.NewReplacer("T", "U", "F(", "G(").Replace(unread)}, want: "b.go",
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
			if filesOf(got) != tc.want {
				t.Errorf("got %q, want findings in %q", got, tc.want)
			}
		})
	}
}

// TestOverrideOptionsCached changes only the options under overrides, and
// then only a dependency, and compares runs with the cache to runs on an
// empty one.
func TestOverrideOptionsCached(t *testing.T) {
	yaml := func(list string) string {
		return `rules:
  staticcheck/ST1003: { level: error, options: { initialisms: [QQ] } }
overrides:
  - files: ["b.go", "dep/b.go"]
    rules:
      staticcheck/ST1003: { level: error, options: { initialisms: [` + list + `] } }
`
	}
	dir, cache := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": yaml("QQ"),
		"a.go":        strings.Replace(abcFile("m", "a"), "\n", "\n\nimport _ \"example.com/m/dep\"\n", 1),
		"b.go":        abcFile("m", "b"),
		"dep/a.go":    abcFile("dep", "a"),
		"dep/b.go":    abcFile("dep", "b"),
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
	writeTree(t, dir, map[string]string{"golyze.yaml": yaml("ABC")})
	check("other options", "b.go dep/b.go")
	writeTree(t, dir, map[string]string{"dep/a.go": abcFile("dep", "a") + "\nfunc Added() {}\n"})
	check("edited dependency", "b.go dep/b.go")
	writeTree(t, dir, map[string]string{"golyze.yaml": yaml("QQ")})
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
		"unknown option":           {id: "staticcheck/ST1003", rule: "error", override: "{ level: error, options: { no-such-option: 2 } }", want: `:5: staticcheck/ST1003: unknown option "no-such-option" (have initialisms)`},
		"unknown option, no rules": {id: "staticcheck/ST1003", override: "{ level: error, options: { no-such-option: 2 } }", want: `:5: staticcheck/ST1003: unknown option "no-such-option" (have initialisms)`},
		"unknown option, off":      {id: "staticcheck/ST1003", rule: "error", override: "{ level: off, options: { no-such-option: 2 } }", want: `:5: staticcheck/ST1003: unknown option "no-such-option" (have initialisms)`},
		"wrong type":               {id: "staticcheck/ST1003", rule: "error", override: "{ level: error, options: { initialisms: x } }", want: `:5: staticcheck/ST1003: option "initialisms": want a list`},
		"Go rule, unknown option":  {id: "local/go-rule", rule: "error", override: "{ level: error, options: { min: 2 } }", want: `:5: local/go-rule: unknown option "min" (have max, names)`},

		"Go rule, list":            {id: "local/go-rule", override: "{ level: error, options: { names: [a, b] } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a list`},
		"Go rule, map":             {id: "local/go-rule", override: "{ level: error, options: { names: { a: b } } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a map`},
		"Go rule, map by number":   {id: "local/go-rule", override: "{ level: error, options: { names: { 1: b } } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not a map`},
		"Go rule, null":            {id: "local/go-rule", override: "{ level: error, options: { names: null } }", want: `:5: local/go-rule: option "names": want a string, a number or a boolean, not null`},
		"Go rule, null for an int": {id: "local/go-rule", override: "{ level: error, options: { max: null } }", want: `:5: local/go-rule: option "max": want a string, a number or a boolean, not null`},

		"Go rule":                           {id: "local/go-rule", rule: "error", override: "{ level: error, options: { max: 2 } }", want: `local/go-rule: the option "max" cannot differ between files`},
		"Go rule, level only":               {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "warning", want: `local/go-rule: the option "max" cannot differ between files`},
		"Go rule, same options":             {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "{ level: warning, options: { max: 2 } }"},
		"Go rule, default":                  {id: "local/go-rule", rule: "{ level: error, options: { max: 3 } }", override: "warning"},
		"Go rule, off":                      {id: "local/go-rule", rule: "{ level: error, options: { max: 2 } }", override: "off"},
		"Go rule, on in some files":         {id: "local/go-rule", rule: "off", override: "{ level: error, options: { max: 2 } }"},
		"facts depend on the option":        {id: "govet/printf", rule: "error", override: "{ level: error, options: { funcs: [example.com/m.F] } }", want: `govet/printf: the option "funcs" cannot differ between files`},
		"facts do not depend on the option": {id: "staticcheck/SA1019", rule: "error", override: "{ level: error, options: { ignore-symbols: [fmt.Print] } }"},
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
