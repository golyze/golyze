package rename

import (
	"fmt"
	"strings"
	"testing"
)

var ids = IDs{"local/old": "local/new", "vet/printf": "govet/printf"}

func TestConfig(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		{"nothing to rename", "rules:\n  local/older: error\nignores: [local/old]\n", ""},
		{"nothing", "", ""},
		{"only a comment", "# local/old: error\n", ""},
		{
			"every way to write a key", "# local/old\nrules:\n\n  local/old:   error   # local/old\n  \"vet/printf\" : {level: warning, options: {x: local/old}}\noverrides:\n- files: [local/old]\n  rules: {'local/old': off}\n-   files: [\"*\"]\n    rules:\n        ? local/old\n        : off\nignores:\n- local/old\n",
			"# local/old\nrules:\n\n  local/new:   error   # local/old\n  \"govet/printf\" : {level: warning, options: {x: local/old}}\noverrides:\n- files: [local/old]\n  rules: {'local/new': off}\n-   files: [\"*\"]\n    rules:\n        ? local/new\n        : off\nignores:\n- local/old\n",
		},
		{"characters of several bytes", "rules: {errcheck/é: {level: off, options: {a: 日本語 😀}}, local/old: error}\n", "rules: {errcheck/é: {level: off, options: {a: 日本語 😀}}, local/new: error}\n"},
		{"other line ends", "rules:\r\n  a/b: off\r\n  local/old: error\r\n", "rules:\r\n  a/b: off\r\n  local/new: error\r\n"},
		{"a byte order mark", "\ufeffrules: {local/old: error}\n", "\ufeffrules: {local/new: error}\n"},
		{"a byte order mark and a long first line", "\ufeff# é\nrules: {a/b: off, local/old: error}\n", "\ufeff# é\nrules: {a/b: off, local/new: error}\n"},
		{"no line end", "rules:\n  local/old: error", "rules:\n  local/new: error"},
		{
			"merged", "x: &x\n  local/old: error\nrules:\n  <<: *x\n  a/b: off\noverrides:\n  - {files: [a], rules: *x}\n  - files: [b]\n    rules: {<<: [*x, {vet/printf: off}]}\n",
			"x: &x\n  local/new: error\nrules:\n  <<: *x\n  a/b: off\noverrides:\n  - {files: [a], rules: *x}\n  - files: [b]\n    rules: {<<: [*x, {govet/printf: off}]}\n",
		},
		{"another document", "rules: {local/old: off}\n---\nrules: {local/old: off}\n", "rules: {local/new: off}\n---\nrules: {local/old: off}\n"},
	} {
		if tc.want == "" {
			tc.want = tc.text
		}
		if got, err := Config([]byte(tc.text), ids); err != nil || string(got) != tc.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", tc.name, err, got, tc.want)
		}
	}
	if got, err := Config([]byte("rules: {a/x: off, b/y: off}\n"), IDs{"a/x": "c/z", "b/y": "c/z"}); err == nil || err.Error() != "line 1: a/x and b/y would both be c/z" {
		t.Errorf("two rules with one new ID: %q, %v", got, err)
	}
	for text, want := range map[string]string{
		"rules: {local/old: off, local/new: off}\n":                "line 1 has local/new already",
		"rules:\n  a/b: off\n  \"local\\x2fold\": off\n":           "line 3 writes local/old in a way that golyze cannot edit",
		"ignores: [&a local/old]\nrules: {*a : off}\n":             "line 2 names local/old by an alias",
		"rules:\n  &a local/old: off\nignores: [*a]\n":             "line 2 writes local/old",
		"rules:\n\tlocal/old: off\n":                               "yaml: ",
		"rules:\n  !!binary bG9jYWwvb2xk: off\n  local/older: x\n": "line 2 writes",
	} {
		if got, err := Config([]byte(text), ids); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %q, error %v, want one with %q", text, got, err, want)
		}
	}
}

func TestComments(t *testing.T) {
	const text = "\ufeff//golyze:ignore-file local/old,a/b x\n//golyze:ignore local/old\npackage p // golyze:ignore local/old\n\n/*golyze:ignore local/old*/ /*\n//golyze:ignore local/old\n*/\n//golyze:ignore\ta/b,local/old,vet/printf, local/old stays\r\nvar s = `\n//golyze:ignore local/old\n` //nolint:local/old\n//golyze:ignore local/older,local/old\nfunc {\n\t//golyze:ignore local/old 日本語 local/old\n\t'\n\tx := 1 //golyze:ignore local/old"
	want := strings.NewReplacer(
		"ignore-file local/old", "ignore-file local/new", "\n//golyze:ignore local/old\npackage", "\n//golyze:ignore local/new\npackage",
		"a/b,local/old,vet/printf, ", "a/b,local/new,govet/printf, ", "older,local/old", "older,local/new", "\t//golyze:ignore local/old 日", "\t//golyze:ignore local/new 日", "1 //golyze:ignore local/old", "1 //golyze:ignore local/new",
	).Replace(text)
	if got := string(Comments([]byte(text), ids)); got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

func TestAnalyzersAs(t *testing.T) {
	const file = "package rules\n\nimport a \"golang.org/x/tools/go/analysis\"\n\nvar all = []*a.Analyzer{{Name: \"x\"}, {Name: \"y\"}, {Name: \"x\", Doc: \"d\"}}\n"
	for _, tc := range []struct{ from, to, want string }{
		{"\"x\"", "\"z\"", "map[x:z y:y]"},
		{"\"y\"", "`z`", "map[x:x y:z]"},
		{"{Name: \"x\"}", "{Name: \"z\"}", ""}, // the other x stays
		{"{Name: \"y\"}, ", "", ""},
		{"\"y\"", "\"\"", ""},
	} {
		now := []byte(strings.ReplaceAll(file, tc.from, tc.to))
		text, names, ok := AnalyzersAs(now, []byte(file))
		if ok != (tc.want != "") || ok && (string(text) != string(now) || fmt.Sprint(names) != tc.want) {
			t.Errorf("%s to %s: %v, %v\n%s", tc.from, tc.to, ok, names, text)
		}
	}
	swapped := []byte(strings.NewReplacer("\"x\"", "\"y\"", "\"y\"", "\"x\"").Replace(file))
	if text, names, ok := AnalyzersAs(swapped, []byte(file)); !ok || string(text) != string(swapped) || fmt.Sprint(names) != "map[x:y y:x]" {
		t.Errorf("swapped: %v, %v\n%s", ok, names, text)
	}
}

func TestAnalyzer(t *testing.T) {
	const text = `package rules

import (
	"errors"

	a "golang.org/x/tools/go/analysis"
)

type Analyzer struct{ Name string }

const old = "old"

var (
	one   = &a.Analyzer{Doc: "old", Name: "old", Requires: []*a.Analyzer{{Name: ` + "`old`" + `}, &a.Analyzer{Name: "two"}}}
	last  = &a.Analyzer{Requires: []*a.Analyzer{{Name: "old"}}, Name: "old"}
	by    = map[string]*a.Analyzer{"old": {Name: "old"}}
	not   = Analyzer{Name: "old"}
	named = a.Analyzer{Name: old}
	err   = errors.New("old")
)
`
	want := strings.NewReplacer(`"old", Name: "old"`, `"old", Name: "new"`, "`old`", "`new`", `{"old": {Name: "old"}}`, `{"old": {Name: "new"}}`, `{{Name: "old"}}, Name: "old"`, `{{Name: "new"}}, Name: "new"`).Replace(text)
	if got := string(Analyzer([]byte(text), "old", "new")); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
