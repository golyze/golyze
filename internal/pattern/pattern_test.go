package pattern

import (
	"path/filepath"
	"slices"
	"strings"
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
			name: "statement sequence with a selected name twice",
			rule: "message: '{x}'\nhint: h\npattern: |\n  $x = $_\n  $*_\n  $x = $_\n",
			src:  "type T struct{ a, b int; t *T }\nfunc f(v, w T) { v.a = 1; w.a = 1; v.b = 1 }\nfunc g(v, w T) { v.t.a = 1; w.t.a = 1; v.t.a = 2 }\nfunc h(p *int, i int) { i = 1; (*p) = 1; *p = 2; i = 2 }",
			want: []string{"v.t.a", "i"},
		},
		{
			name: "the statements between are the longest run",
			rule: "message: '{x}'\nhint: h\npattern: |\n  a()\n  $*x\n  b()\n",
			src:  "func a() {}\nfunc b() {}\nfunc f() { b(); a(); c(); b(); d(); b(); a() }",
			want: []string{"c(), b(), d()"},
		},
		{
			name: "two lists in the arguments",
			rule: "message: '{x}'\nhint: h\npattern: f($*x, 0, $*_, $y)\n",
			src:  "func f(...int) {}\nfunc g() { f(0); f(0, 1); f(1, 0, 2, 0, 3); f(1, 0) }",
			want: []string{"", "1, 0, 2"},
		},
		{
			name: "not-inside",
			rule: "message: 'panic'\nhint: h\npattern: panic($_)\nnot-inside: ['func init() { $*_ }']\n",
			src:  "func init() { panic(1) }\nfunc f() { panic(2) }",
			want: []string{"panic"},
		},
		{
			name: "has, nested",
			rule: "message: 'defer in loop'\nhint: h\npattern: 'for $_, $_ := range $_ { $*_ }'\nhas: ['defer $_($*_)']\n",
			src:  "func f(a []int, g func()) { for _, v := range a { if v > 0 { defer g() } }; for _, v := range a { g(); _ = v } }",
			want: []string{"defer in loop"},
		},
		{
			name: "has, any of the list",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nhas: ['panic($_)', 'os.Exit($_)']\n",
			src:  "func a() { panic(1) }\nfunc b() { os.Exit(1) }\nfunc c() {}",
			want: []string{"a", "b"},
		},
		{
			name: "not-has",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nnot-has: ['defer $_($*_)', 'return']\n",
			src:  "func a(g func()) { defer g() }\nfunc b() { return }\nfunc c() {}",
			want: []string{"c"},
		},
		{
			name: "not-has, nested",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nnot-has: ['recover()']\n",
			src:  "func a() { defer func() { recover() }() }\nfunc b() {}",
			want: []string{"b"},
		},
		{
			name: "shared metavariable in has",
			rule: "message: '{db}'\nhint: h\npattern: 'func($db *sql.DB) { $*_ }'\nhas: ['$db.Ping()']\n",
			src:  "var _ = func(a *sql.DB) { a.Ping() }\nvar o *sql.DB\nvar _ = func(b *sql.DB) { o.Ping() }",
			want: []string{"a"},
		},
		{
			name: "shared metavariable in not-has",
			rule: "message: '{tx}'\nhint: h\npattern: |\n  $tx := begin()\n  $*_\nnot-has: ['$tx.Commit()']\n",
			src:  "func a() { x := begin(); x.Commit() }\nfunc b() { y := begin(); z.Commit() }",
			want: []string{"y"},
		},
		{
			name: "statement sequence has only its statements",
			rule: "message: 'locked {m}'\nhint: h\npattern: |\n  $m.Lock()\n  $*_\n  $m.Unlock()\nhas: ['return']\n",
			src:  "func a(mu *sync.Mutex, c bool) { mu.Lock(); if c { return }; mu.Unlock() }\nfunc b(mu *sync.Mutex) { mu.Lock(); mu.Unlock(); return }",
			want: []string{"locked mu"},
		},
		{
			name: "the match itself is not inside it",
			rule: "message: 'nested'\nhint: h\npattern: f($*_)\nhas: ['f($*_)']\n",
			src:  "func f(...int) int { return 0 }\nfunc g() { f(1); f(f()) }",
			want: []string{"nested"},
		},
		{
			name: "where on a metavariable of has",
			rule: "message: 'loop'\nhint: h\npattern: 'for { $*_ }'\nhas: ['use($v)']\nwhere:\n  v: { type: error }\n",
			src:  "func use(any) {}\nfunc f(err error) { for { use(1) }; for { use(1); use(err) } }",
			want: []string{"loop"},
		},
		{
			name: "has a statement sequence among the matched statements",
			rule: "message: 'locked {m}'\nhint: h\npattern: |\n  $m.Lock()\n  $*_\n  $m.Unlock()\nhas: [\"a()\\nb()\"]\n",
			src:  "func f(mu *sync.Mutex) { mu.Lock(); a(); b(); mu.Unlock() }\nfunc g(mu *sync.Mutex) { mu.Lock(); b(); a(); mu.Unlock() }",
			want: []string{"locked mu"},
		},
		{
			name: "not-has tries the next statement of the block",
			rule: "message: '{tx}'\nhint: h\npattern: |\n  $tx := begin()\n  $*_\nnot-has: ['$tx.Commit()']\n",
			src:  "func f() { a := begin(); a.Commit(); b := begin(); work(b) }",
			want: []string{"b"},
		},
		{
			name: "has tries the next statement of the block",
			rule: "message: '{x}'\nhint: h\npattern: |\n  $x := open()\n  $*_\nhas: ['$x.Close()']\n",
			src:  "func f() { a := open(); b := open(); b.Close(); use(a) }",
			want: []string{"b"},
		},
		{
			name: "a leading list keeps the whole match",
			rule: "message: 'commit'\nhint: h\npattern: |\n  $*_\n  commit()\nnot-has: ['log()']\n",
			src:  "func f() { log(); work(); commit() }",
			want: nil,
		},
		{
			name: "shared parameter list",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f($*p) { $*_ }'\nhas: ['func($*p) { $*_ }']\n",
			src:  "func a(x int) { _ = func(x int) {} }\nfunc b(x int) { _ = func(y string) {} }",
			want: []string{"a"},
		},
		{
			name: "has tries a shorter statement sequence",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nhas: [\"begin()\\n$*_\\n$x.Close()\"]\nwhere:\n  x: { type: '*os.File' }\n",
			src:  "var file *os.File\nvar conn net.Conn\nfunc begin() {}\nfunc a() { begin(); file.Close(); conn.Close() }\nfunc b() { begin(); conn.Close() }",
			want: []string{"a"},
		},
		{
			name: "a statement sequence of has is found in a case body",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nhas: [\"a()\\nb()\"]\n",
			src:  "func a() {}\nfunc b() {}\nfunc s(c bool) {}\nfunc t() { switch { case true: a(); b() } }\nfunc u(c chan int) {}\nfunc v() { var c chan int; select { case <-c: a(); b() } }",
			want: []string{"t", "v"},
		},
		{
			name: "struct tags are part of a shared field",
			rule: "message: 'same'\nhint: h\npattern: 'f(struct{ $*s }{}, struct{ $*s }{})'\n",
			src:  "func f(any, any) {}\nfunc g() { f(struct{ X int `a` }{}, struct{ X int `b` }{}); f(struct{ Y int `a` }{}, struct{ Y int `a` }{}) }",
			want: []string{"same"},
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
		"no hint":         "message: m\npattern: f()\n",
		"bad pattern":     "message: m\nhint: h\npattern: 'func ('\n",
		"unknown var":     "message: m\nhint: h\npattern: f($x)\nwhere:\n  y: { type: int }\n",
		"message var":     "message: '{y}'\nhint: h\npattern: f($x)\n",
		"option type":     "message: m\nhint: h\npattern: f()\noptions:\n  o: { type: float }\n",
		"unknown field":   "message: m\nhint: h\npattern: f()\nwhen: {}\n",
		"message has var": "message: '{x}'\nhint: h\npattern: f()\nhas: ['g($x)']\n",
		"where not-has":   "message: m\nhint: h\npattern: f()\nnot-has: ['g($x)']\nwhere:\n  x: { type: int }\n",
		"where both":      "message: m\nhint: h\npattern: f()\nhas: ['g($x)']\nnot-has: ['k($x)']\nwhere:\n  x: { type: int }\n",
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

func TestLoadErrorsNameTheKey(t *testing.T) {
	for _, key := range []string{"inside", "not-inside", "has", "not-has"} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, "message: m\nhint: h\npattern: f()\n"+key+": ['func (']\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), ": "+key+": ") {
			t.Errorf("%s: got %v", key, err)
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
