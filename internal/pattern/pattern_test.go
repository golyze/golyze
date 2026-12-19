package pattern

import (
	"path/filepath"
	"slices"
	"testing"
)

func rule(t *testing.T, yaml string) *Rule {
	t.Helper()
	p := filepath.Join(t.TempDir(), "r.yaml")
	if err := writeFile(p, yaml); err != nil {
		t.Fatal(err)
	}
	r, err := LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestExamples(t *testing.T) {
	r, err := LoadFile("testdata/no-banned-call.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range r.Test() {
		t.Error(err)
	}
}

func TestMatching(t *testing.T) {
	for _, tc := range []struct {
		name, rule, src string
		want            []string
	}{
		{
			name: "variadic args and repeated metavariable",
			rule: "message: 'same {x}'\nhint: h\npattern: append($x, $x)\n",
			src:  "func f(a, b []int) { _ = append(a, a); _ = append(a, b) }",
			want: []string{"same a"},
		},
		{
			name: "type condition",
			rule: "message: '{e}'\nhint: h\npattern: fmt.Sprintf($*_, $e)\nwhere:\n  e: { type: error }\n",
			src:  "func f(err error, n int) { _ = fmt.Sprintf(\"%v\", err); _ = fmt.Sprintf(\"%d\", n) }",
			want: []string{"err"},
		},
		{
			name: "implements",
			rule: "message: '{v}'\nhint: h\npattern: fmt.Println($v)\nwhere:\n  v: { implements: fmt.Stringer }\n",
			src:  "type T struct{}\nfunc (T) String() string { return \"\" }\nfunc f() { fmt.Println(T{}); fmt.Println(1) }",
			want: []string{"T{}"},
		},
		{
			name: "statement sequence",
			rule: "message: 'lock {m}'\nhint: h\npattern: |\n  $m.Lock()\n  $m.Unlock()\n",
			src:  "func f(mu *sync.Mutex) { mu.Lock(); mu.Unlock(); mu.Lock(); defer mu.Unlock() }",
			want: []string{"lock mu"},
		},
		{
			name: "not-inside",
			rule: "message: 'panic'\nhint: h\npattern: panic($_)\nnot-inside: ['func init() { $*_ }']\n",
			src:  "func init() { panic(1) }\nfunc f() { panic(2) }",
			want: []string{"panic"},
		},
		{
			name: "method object",
			rule: "message: 'do'\nhint: h\npattern: $c.Do($_)\nwhere:\n  c: { not: { text: '^ok$' } }\n",
			src:  "func f(c, ok *http.Client, r *http.Request) { c.Do(r); ok.Do(r) }",
			want: []string{"do"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rule(t, tc.rule)
			opts, _ := r.Resolve(nil)
			got, err := r.Run(tc.src, opts)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLoadErrors(t *testing.T) {
	for name, y := range map[string]string{
		"no hint":       "message: m\npattern: f()\n",
		"bad pattern":   "message: m\nhint: h\npattern: 'func ('\n",
		"unknown var":   "message: m\nhint: h\npattern: f($x)\nwhere:\n  y: { type: int }\n",
		"message var":   "message: '{y}'\nhint: h\npattern: f($x)\n",
		"option type":   "message: m\nhint: h\npattern: f()\noptions:\n  o: { type: float }\n",
		"unknown field": "message: m\nhint: h\npattern: f()\nwhen: {}\n",
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, y); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestResolve(t *testing.T) {
	r, err := LoadFile("testdata/no-banned-call.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(map[string]any{"functions": "time.Now"}); err == nil {
		t.Error("a string for a []string option should fail")
	}
	if _, err := r.Resolve(map[string]any{"other": 1}); err == nil {
		t.Error("an unknown option should fail")
	}
	got, err := r.Resolve(map[string]any{"functions": []any{"os.Exit"}})
	if err != nil || !slices.Equal(got["functions"].([]string), []string{"os.Exit"}) {
		t.Errorf("got %v, %v", got, err)
	}
}
