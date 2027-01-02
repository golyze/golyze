package config

import (
	"bytes"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/golyze/golyze/internal/rename"
)

var atLineOf = regexp.MustCompile(`^/x/\.golyze\.yaml(?::(\d+))?: `)

// Whatever a file holds, the lines that golyze finds are those of the entries that it
// decodes, an error names a line of the file, and an edit changes only what it is for.
func FuzzReader(f *testing.F) {
	for _, s := range []string{
		"rules:\n  local/old: error\n",
		"extends: [golyze:recommended]\nrules: {local/old: {level: error, options: {a: [1, x]}, fix: safe, premise: {go: \"<1.22\", require: {a.b/c: \">=v1\"}}, style: true}}\n",
		"overrides:\n- files: [\"a{b,c}/**\", \"!x\"]\n  rules: {local/old: off}\nignores: [a, null, b]\nbuilds: {d: {tags: [e2e]}}\n",
		"rules: &r\n  local/old: &e error\n  a/b: *e\noverrides: [{files: [x], rules: {<<: *r}}, {files: [y], rules: *r}]\n",
		"rules:\n  ? local/old\n  : level: error\n  'x': !!str off\n",
		"rules: {a/b: {levl: error}}\n", "rules: [a]\n", "builds: {tags: [a]}\n", "\ufeffrules: {local/old: error}\n---\n", "a: 1\n---\nb: 2\n",
		"rules: {local/old: |\n  error\n}\n", "x: &x [*x]\nrules: {*x : off}\n", "<<: [{rules: {local/old: error}}, {rules: {a/b: off}}]\n",
		"rules: {<<: {}, {}}\n", "x: &x {a/b: off}\nrules:\n  <<: *x\n  [a]: error\n", "rules:\n  a/b: {options: {<<: {{}: 1}}}\n",
		"rules:\n  a/b: off\n c/d: off\n", "rules: {a/b: off", "rules:\n\ta/b: off\n", "rules: {a/b: *x}\n", "rules: \x01\n",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if bytes.HasPrefix(data, []byte("\xfe\xff")) || bytes.HasPrefix(data, []byte("\xff\xfe")) {
			return // UTF-16, whose lines are not counted here
		}
		const path = "/x/.golyze.yaml"
		count := bytes.Count(data, []byte("\n")) + bytes.Count(data, []byte("\r")) + bytes.Count(data, []byte("\u0085")) + bytes.Count(data, []byte("\u2028")) + bytes.Count(data, []byte("\u2029")) + 1
		c, _ := parse(path, data, source{func(string) (map[string]Rule, error) { return nil, nil }, func(string) ([]byte, error) { return nil, os.ErrNotExist }, false}, []string{path})
		in, inErr := decode(path, data)
		if inErr != nil {
			m := atLineOf.FindStringSubmatch(inErr.Error())
			if m == nil {
				t.Fatalf("%q: no place in %v", data, inErr)
			}
			if n, _ := strconv.Atoi(m[1]); m[1] != "" && (n < 1 || n > count) {
				t.Fatalf("%q: line of %v", data, inErr)
			}
			for _, internal := range []string{"config.", "interface", "map[", "unmarshal"} {
				if strings.Contains(inErr.Error(), internal) && !bytes.Contains(data, []byte(internal)) {
					t.Errorf("%q: %v", data, inErr)
				}
			}
		} else {
			at, err := readLines(data)
			if err != nil {
				t.Fatalf("%q: %v", data, err)
			}
			same := func(got map[string]int, want map[string]ruleValue) {
				delete(got, "") // the decoder drops an entry without a key
				if _, ok := want[""]; !ok && len(got) != len(want) {
					t.Errorf("%q: lines %v of %v", data, got, want)
				}
				for id := range want {
					if id != "" && (got[id] < 1 || got[id] > count) {
						t.Errorf("%q: no line for %q: %v", data, id, got)
					}
				}
			}
			same(at.rules, in.Rules)
			if len(at.extends) != len(in.Extends) || len(at.overrides) != len(in.Overrides) || len(at.ignores) != len(in.Ignores) || len(at.builds) != len(in.Builds) {
				t.Fatalf("%q: %+v for %+v", data, at, in)
			}
			for i, o := range in.Overrides {
				same(at.overrides[i].rules, o.Rules)
				if len(at.overrides[i].files) != len(o.Files) {
					t.Errorf("%q: %+v for %+v", data, at, in)
				}
			}
		}
		old := rename.IDs{"local/old": "local/brand_new"}
		out, err := rename.Config(data, old)
		if err != nil {
			return
		}
		if inErr == nil {
			after, err := decode(path, out)
			if err != nil {
				t.Fatalf("%q to %q: %v", data, out, err)
			}
			move := func(rules map[string]ruleValue) {
				if v, ok := rules["local/old"]; ok {
					delete(rules, "local/old")
					rules["local/brand_new"] = v
				}
			}
			move(in.Rules)
			for _, o := range in.Overrides {
				move(o.Rules)
			}
			a, _ := yaml.Marshal(plainOf(in))
			b, _ := yaml.Marshal(plainOf(after))
			if !bytes.Equal(a, b) {
				t.Errorf("%q to %q:\n%s\n%s", data, out, a, b)
			}
		}
		if !bytes.Equal(out, data) {
			back, err := rename.Config(out, rename.IDs{"local/brand_new": "local/old"})
			if err != nil || !bytes.Equal(back, data) && !bytes.Contains(data, []byte("brand_new")) {
				t.Errorf("%q to %q to %q: %v", data, out, back, err)
			}
		}
		if c == nil {
			return
		}
		if r, ok := c.Rules["local/old"]; ok && r.Level == Error {
			low, err := rename.Lower(data, "local/old", r.Line)
			if err != nil {
				return
			}
			d, err := parse(path, low, source{func(string) (map[string]Rule, error) { return nil, nil }, func(string) ([]byte, error) { return nil, os.ErrNotExist }, false}, []string{path})
			if err != nil || d.Rules["local/old"].Level != Warning {
				t.Errorf("%q lowered to %q: %v", data, low, err)
			}
		}
	})
}

// plainOf has the nodes of premises and fixes by their text.
func plainOf(f file) any {
	rules := func(in map[string]ruleValue) map[string]any {
		out := map[string]any{}
		for id, r := range in {
			out[id] = []any{r.Level, r.Options, resolve(&r.Fix).Value, r.Style}
		}
		return out
	}
	out := []any{f.Extends, rules(f.Rules), f.Ignores, f.Builds}
	for _, o := range f.Overrides {
		out = append(out, o.Files, rules(o.Rules))
	}
	return out
}
