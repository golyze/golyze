package pattern

import (
	"go/build"
	"go/types"
	"os"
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
	for _, err := range NewTester().Test(r) {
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
			name: "a statement sequence in the bodies of clauses",
			rule: "message: '{m}'\nhint: h\npattern: |\n  $m.Lock()\n  $m.Unlock()\n",
			src:  "func f(a, b, c, d, e *sync.Mutex, k any, ch chan int) {\n switch { case true: a.Lock(); a.Unlock() }\n switch k.(type) { case int: b.Lock(); b.Unlock()\n default: c.Lock(); c.Unlock() }\n select { case <-ch: d.Lock(); d.Unlock()\n default: e.Lock(); e.Unlock() } }",
			want: []string{"a", "b", "c", "d", "e"},
		},
		{
			name: "a statement sequence does not span two clauses",
			rule: "message: 'm'\nhint: h\npattern: |\n  a()\n  $*_\n  b()\n",
			src:  "func a() {}\nfunc b() {}\nfunc f(k int) { switch k { case 1: a()\n case 2: b() } }",
			want: nil,
		},
		{
			name: "inside a statement sequence of a clause body",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\ninside: [\"begin()\\n$*_\"]\n",
			src:  "func begin() {}\nfunc use(int) {}\nfunc f(k int) { switch k { case 1: begin(); use(1)\n case 2: use(2) } }",
			want: []string{"1"},
		},
		{
			name: "a statement sequence of a clause body does not enclose its expressions and communication",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\ninside: [\"begin()\\n$*_\"]\n",
			src:  "func begin() {}\nfunc use(int) int { return 0 }\nfunc f(k int, c chan int) { switch k { case use(1): begin() }\n select { case c <- use(2): begin()\n case <-c: begin(); use(3) } }",
			want: []string{"3"},
		},
		{
			name: "inside a statement sequence is between its statements",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\ninside: [\"$m.Lock()\\n$*_\\n$m.Unlock()\"]\n",
			src:  "func use(int) {}\nfunc f(a, b *sync.Mutex) { use(1); a.Lock(); use(2); a.Unlock(); use(3); a.Lock(); b.Lock(); a.Unlock(); if true { use(4) }; b.Unlock(); func() { use(5) }() }",
			want: []string{"2", "4"},
		},
		{
			name: "not-inside a statement sequence is before and after its statements",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\nnot-inside: [\"$m.Lock()\\n$*_\\n$m.Unlock()\"]\n",
			src:  "func use(int) {}\nfunc f(a *sync.Mutex) { use(1); a.Lock(); use(2); a.Unlock(); use(3); a.Lock(); use(4); a.Unlock(); use(5) }",
			want: []string{"1", "3", "5"},
		},
		{
			name: "a statement sequence spans its first and last statement",
			rule: "message: '{m}'\nhint: h\npattern: $m.Lock()\nnot-inside: [\"$m.Lock()\\ndefer $m.Unlock()\"]\n",
			src:  "func f(a, b *sync.Mutex) { a.Lock(); defer a.Unlock(); b.Lock() }",
			want: []string{"b"},
		},
		{
			name: "a statement sequence with a list at an end spans up to there",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\ninside: [\"begin()\\n$*_\", \"$*_\\nend()\"]\n",
			src:  "func use(int) {}\nfunc begin() {}\nfunc end() {}\nfunc f() { use(1); begin(); use(2); end(); use(3); end(); use(4) }",
			want: []string{"2", "3"},
		},
		{
			name: "has and not-has on a match in a clause body",
			rule: "message: '{tx}'\nhint: h\npattern: |\n  $tx := begin()\n  $*_\nnot-has: ['$tx.Commit()']\n",
			src:  "func f(k int) { switch k { case 1: a := begin(); a.Commit()\n case 2: b := begin(); work(b) } }",
			want: []string{"b"},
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
		{
			name: "a local has no name in object",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\nwhere:\n  x: { object: { in: [p.New, p.T, p.c, p.len, len] } }\n",
			src: `func New() {}
type T struct{ New func() }
const c = 0
func use(any) {}
func f(t T, New func()) {
	use(New)
	use(t.New)
	{
		const c = 1
		len := 2
		use(c)
		use(len)
	}
	use(c)
}
func g(x any) (New int) {
	use(New)
	switch New := x.(type) {
	default:
		use(New)
	}
	return
}
func h() { use(New) }`,
			want: []string{"t.New", "c", "New"},
		},
		{
			name: "not inside not narrows the outer not",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { not: { type: int, not: { text: '^ok' } } }\n",
			src:  "func take(any) {}\nfunc f(okInt, badInt int) { take(okInt); take(badInt) }",
			want: []string{"okInt"},
		},
		{
			name: "not not",
			rule: "message: '{x}'\nhint: h\npattern: use($x)\nwhere:\n  x: { not: { not: { type: int } } }\n",
			src:  "func use(any) {}\nfunc f(n int, s string) { use(n); use(s) }",
			want: []string{"n"},
		},
		{
			name: "a $ in a string is plain text",
			rule: "message: 'home'\nhint: h\npattern: 'os.ExpandEnv(\"$HOME\")'\n",
			src:  "func f() { _ = os.ExpandEnv(\"$HOME\"); _ = os.ExpandEnv(\"HOME\") }",
			want: []string{"home"},
		},
		{
			name: "a $ in a string or rune literal beside a metavariable",
			rule: "message: '{x}'\nhint: h\npattern: 'f($x, \"^a$x\", ''$'', `$$*_`)'\n",
			src:  "func f(int, string, rune, string) {}\nfunc g() { f(1, \"^a$x\", '$', `$$*_`); f(2, \"^ab\", '$', `$$*_`) }",
			want: []string{"1"},
		},
		{
			name: "a $ in a string of has and not-has",
			rule: "message: '{f}'\nhint: h\npattern: 'func $f() { $*_ }'\nhas: ['a(\"$v\")']\nnot-has: ['a(\"$w\")']\n",
			src:  "func a(string) {}\nfunc s() { a(\"$v\") }\nfunc t() { a(\"v\") }\nfunc u() { a(\"$v\"); a(\"$w\") }",
			want: []string{"s"},
		},
		{
			name: "a type condition takes byte for uint8",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: '[]uint8' }\n",
			src:  "type Byte = byte\nfunc take(any) {}\nfunc f(a []byte, b []uint8, c []Byte, d []rune) { take(a); take(b); take(c); take(d) }",
			want: []string{"a", "b", "c"},
		},
		{
			name: "a type condition takes any for interface{}",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: 'map[rune]any' }\n",
			src:  "type Any = interface{}\nfunc take(any) {}\nfunc f(a map[int32]interface{}, b map[rune]Any, c map[rune]interface{ M() }) { take(a); take(b); take(c) }",
			want: []string{"a", "b"},
		},
		{
			name: "a type condition looks through aliases at any depth",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: 'func(p []string) struct{F *string; G [2]chan p.List[uint8]}' }\n",
			src:  "type Name = string\ntype List[T any] []T\nfunc take(any) {}\nfunc f(a func(p []Name) struct{ F *Name; G [2]chan List[byte] }, b func(p []int) struct{}) { take(a); take(b) }",
			want: []string{"a"},
		},
		{
			name: "a type condition that names an alias keeps to its spelling",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: '*p.ID' }\n",
			src:  "type ID = string\nfunc take(any) {}\nfunc f(a *ID, b *string) { take(a); take(b) }",
			want: []string{"a"},
		},
		{
			name: "a type condition keeps an embedded alias apart",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: 'struct{string}' }\n",
			src:  "type ID = string\nfunc take(any) {}\nfunc f(a struct{ ID }, b struct{ string }) { take(a); take(b) }",
			want: []string{"b"},
		},
		{
			name: "a type parameter named as a predeclared type is not that type",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { type: string }\n",
			src:  "func take(any) {}\nfunc f[string any](x string) { take(x) }",
			want: nil,
		},
		{
			name: "not type drops the other spellings too",
			rule: "message: '{x}'\nhint: h\npattern: take($x)\nwhere:\n  x: { not: { type: '[]byte' } }\n",
			src:  "func take(any) {}\nfunc f(a []uint8, b []int8) { take(a); take(b) }",
			want: []string{"b"},
		},
		{
			name: "a metavariable as a statement is any statement",
			rule: "message: '{s}'\nhint: h\npattern: 'if $_ { $s }'\n",
			src:  "func g() {}\nfunc f(c bool, n int, ch chan int) { if c { g() }; if c { n++ }; if c { n = 2 }; if c { <-ch }; if c { n := 1; _ = n }; if c { for {} }; if c { return } }",
			want: []string{"g()", "n++", "n = 2", "<-ch", "for {\n}", "return"},
		},
		{
			name: "a clause is not a statement",
			rule: "message: '{s}'\nhint: h\npattern: '{ $s }'\n",
			src:  "func f(n int, c chan int) { switch n { case 1: n++; n++ }; select { case <-c: } }",
			want: nil,
		},
		{
			name: "a metavariable as the last statement of a sequence",
			rule: "message: '{s}'\nhint: h\npattern: |\n  g()\n  $s\n",
			src:  "func g() {}\nfunc f(n int) { g(); n = 2 }",
			want: []string{"n = 2"},
		},
		{
			name: "a statement metavariable used twice",
			rule: "message: '{s}'\nhint: h\npattern: |\n  $s\n  $s\n",
			src:  "func f(n int) { n++; n++ }\nfunc g(n int) { n++; n-- }",
			want: []string{"n++"},
		},
		{
			name: "a condition on a statement metavariable keeps to the expression of a call",
			rule: "message: '{s}'\nhint: h\npattern: 'if $_ { $s }'\nwhere:\n  s: { type: int }\n",
			src:  "func g() int { return 0 }\nfunc f(c bool, n int) { if c { g() }; if c { n++ } }",
			want: []string{"g()"},
		},
		{
			name: "a var declaration at package level and in a function",
			rule: "message: '{x}'\nhint: h\npattern: var $x = g($_)\n",
			src:  "func g(int) int { return 0 }\nvar a = g(1)\nvar (\n\tb = g(2)\n)\nfunc f() { var c = g(3); _ = c }",
			want: []string{"a", "b", "c"},
		},
		{
			name: "a type declaration at package level",
			rule: "message: '{x}'\nhint: h\npattern: type $x struct{ sync.Mutex }\n",
			src:  "type T struct{ sync.Mutex }\ntype U struct{}",
			want: []string{"T"},
		},
		{
			name: "a const declaration at package level",
			rule: "message: '{x}'\nhint: h\npattern: const $x = 42\n",
			src:  "const a = 42\nconst b = 43",
			want: []string{"a"},
		},
		{
			name: "an import, alone and in a group",
			rule: "message: 'ioutil'\nhint: h\npattern: import \"io/ioutil\"\n",
			src:  "import \"io/ioutil\"\nimport (\n\t\"io/ioutil\"\n)\nimport (\n\t\"os\"\n\t\"io/ioutil\"\n\tx \"io/ioutil\"\n)\nvar _ = \"io/ioutil\"",
			want: []string{"ioutil", "ioutil", "ioutil"},
		},
		{
			name: "a named import in a group",
			rule: "message: '{n}'\nhint: h\npattern: import $n \"io/ioutil\"\n",
			src:  "import (\n\ta \"io/ioutil\"\n\t\"io/ioutil\"\n\tb \"io/ioutil\"\n)",
			want: []string{"a", "b"},
		},
		{
			name: "inside and not-inside an import",
			rule: "message: '{s}'\nhint: h\npattern: $s\nwhere:\n  s: { text: '^\"' }\ninside: ['import \"os\"']\n",
			src:  "import (\n\t\"os\"\n\t\"io\"\n)\nvar _ = \"os\"",
			want: []string{"\"os\""},
		},
		{
			name: "inside and not-inside a declaration at package level",
			rule: "message: '{x}'\nhint: h\npattern: g($x)\nnot-inside: ['const $_ = g($_)']\ninside: ['var $_ = $_']\n",
			src:  "func g(int) int { return 0 }\nvar a = g(1)\nconst b = g(2)\nfunc f() { g(3) }",
			want: []string{"1"},
		},
		{
			name: "a key and its value in not-has",
			rule: "message: '{x}'\nhint: h\npattern: 'var $x = &http.Client{$*_}'\nnot-has: ['Timeout: $_']\n",
			src:  "var a = &http.Client{Timeout: time.Second}\nvar b = &http.Client{}\nvar c = &http.Client{Jar: nil}",
			want: []string{"b", "c"},
		},
		{
			name: "a key and its value in has, with a condition",
			rule: "message: '{x}'\nhint: h\npattern: 'var $x = $_'\nhas: ['$_: $v']\nwhere:\n  v: { type: string }\n",
			src:  "var a = map[int]string{1: \"a\"}\nvar b = map[int]int{1: 1}\nvar c = []string{\"c\"}",
			want: []string{"a"},
		},
		{
			name: "inside a key and its value",
			rule: "message: '{x}'\nhint: h\npattern: g($x)\ninside: ['A: $_']\n",
			src:  "type T struct{ A, B int }\nfunc g(int) int { return 0 }\nvar a = T{A: g(1), B: g(2)}",
			want: []string{"1"},
		},
		{
			name: "a key and its value, and a labeled statement",
			rule: "message: '{x}'\nhint: h\npattern: 'A: $x'\n",
			src:  "type T struct{ A, B int }\nvar a = T{A: 1, B: 2}\nfunc g() {\nA:\n\tg()\n\tgoto A\n}",
			want: []string{"1", "g()"},
		},
		{
			name: "a labeled statement only",
			rule: "message: '{l}'\nhint: h\npattern: '$l: $_;'\n",
			src:  "type T struct{ A int }\nvar a = T{A: 1}\nfunc g() {\nL:\n\tg()\n\tgoto L\n}",
			want: []string{"L"},
		},
		{
			name: "a key that is no name",
			rule: "message: '{v}'\nhint: h\npattern: '\"a\": $v'\n",
			src:  "var a = map[string]int{\"a\": 1, \"b\": 2}",
			want: []string{"1"},
		},
		{
			name: "a value without its type",
			rule: "message: '{v}'\nhint: h\npattern: 'A: {$v}'\n",
			src:  "const A = \"a\"\nvar a = map[string][]int{A: {1}, \"b\": {2}}",
			want: []string{"1"},
		},
		{
			name: "a key and its value before a comma and a comment",
			rule: "message: '{v}'\nhint: h\npattern: |\n  A: $v, // the first\n",
			src:  "type T struct{ A, B int }\nvar a = T{A: 1, B: 2}",
			want: []string{"1"},
		},
		{
			name: "a key and its value before a comment",
			rule: "message: '{v}'\nhint: h\npattern: |\n  A: $v // the first\n",
			src:  "type T struct{ A, B int }\nvar a = T{A: 1, B: 2}",
			want: []string{"1"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rule(t, tc.rule)
			opts, _ := r.Resolve(nil)
			got, err := NewTester().Run(r, tc.src, opts)
			if err != nil {
				t.Fatal(err)
			}
			if got := messages(got); !slices.Equal(got, tc.want) {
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
		"var in string":   "message: m\nhint: h\npattern: f(\"$x\")\nwhere:\n  x: { type: int }\n",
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

func TestLoadRejectsWhatIsNoPair(t *testing.T) {
	for pattern, want := range map[string]string{
		"A: $*_":           "not-has: a key and its value are one expression each",
		"$*k: $_":          "not-has: a key and its value are one expression each",
		"A: $_, B: $_":     "not-has: several elements of a literal are no pattern",
		"$*_, A: $_, $*_":  "not-has: several elements of a literal are no pattern",
		"$_, $_":           "not-has: not a Go expression, statement or declaration",
		"A: 1} + _{B: 2":   "not-has: not a Go expression, statement or declaration",
		"\"a\": $_; b: $_": "not-has: not a Go expression, statement or declaration",
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, "message: m\nhint: h\npattern: f()\nnot-has: ['"+pattern+"']\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %s", pattern, err, want)
		}
	}
}

func TestOptionInTypeAndText(t *testing.T) {
	const src = "func sink(any) {}\nfunc f(secretKey string, n int, b []byte) { sink(secretKey); sink(n); sink(b) }"
	for _, tc := range []struct {
		where string
		opts  map[string]any
		want  []string
	}{
		{"text: $options.names", nil, []string{"secretKey"}},
		{"text: $options.names", map[string]any{"names": "^n$"}, []string{"n"}},
		{"text: $options.names", map[string]any{"names": ""}, []string{"secretKey", "n", "b"}},
		{"not: { text: $options.names }", nil, []string{"n", "b"}},
		{"type: $options.banned", nil, []string{"n"}},
		{"type: $options.banned", map[string]any{"banned": "[]byte"}, []string{"b"}},
		{"type: $options.banned", map[string]any{"banned": ""}, nil},
		{"not: { type: $options.banned }", nil, []string{"secretKey", "b"}},
		{"type: $options.banned, text: $options.names", map[string]any{"names": "n"}, []string{"n"}},
		{"type: $options.banned, not: { text: $options.banned }", map[string]any{"banned": "int"}, []string{"n"}},
		{"text: '\\$options.names'", nil, nil},
	} {
		r := rule(t, "message: '{x}'\nhint: h\npattern: sink($x)\noptions:\n  names: { type: string, default: ^secret }\n  banned: { type: string, default: int }\nwhere:\n  x: { "+tc.where+" }\n")
		opts, err := r.Resolve(tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		found, err := NewTester().Run(r, src, opts)
		if err != nil {
			t.Fatal(err)
		}
		if got := messages(found); !slices.Equal(got, tc.want) {
			t.Errorf("%s with %v: got %q, want %q", tc.where, tc.opts, got, tc.want)
		}
	}
}

// Taken as plain text, each of these would make a rule that finds nothing.
func TestLoadRejectsOption(t *testing.T) {
	for where, want := range map[string]string{
		"text: $options.nmaes":                       "text: $options.nmaes is not a string option",
		"text: $options.max":                         "text: $options.max is not a string option",
		"text: $options.list":                        "text: $options.list is not a string option",
		"text: ^$options.names":                      "more than $options.<name>",
		"text: $options.names$":                      "text: $options.names$ is not a string option",
		"text: $options.broken":                      "text: default of option broken: error parsing regexp",
		"not: { text: $options.broken }":             "text: default of option broken: error parsing regexp",
		"type: $options.max":                         "type: $options.max is not a string option",
		"type: '*$options.names'":                    "more than $options.<name>",
		"not: { type: $options.nmaes }":              "type: $options.nmaes is not a string option",
		"implements: $options.names":                 "implements: \"$options.names\": it takes no option",
		"not: { assignable-to: '*$options.names' } ": "assignable-to: \"*$options.names\": it takes no option",
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, "message: m\nhint: h\npattern: f($x)\noptions:\n  names: { type: string }\n  broken: { type: string, default: '(' }\n  max: { type: int }\n  list: { type: '[]string' }\nwhere:\n  x: { "+where+" }\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), "where.x: ") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", where, err, want)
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

func TestLoadRejectsUnknownConditionKey(t *testing.T) {
	for name, tc := range map[string]struct{ where, key string }{
		"condition":   {"  x: { typ: string }\n", "typ"},
		"under not":   {"  x: { not: { tyep: string } }\n", "tyep"},
		"object":      {"  x: { object: { in: [time.Now], inn: [] } }\n", "inn"},
		"merged":      {"  x: { <<: { typ: string } }\n", "typ"},
		"second name": {"  x: { type: string }\n  y: { txet: a }\n", "txet"},
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, "message: m\nhint: h\npattern: f($x, $y)\nwhere:\n"+tc.where); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), "field "+tc.key+" not found") {
			t.Errorf("%s: got %v", name, err)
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

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		name, example string
		reported      bool
	}{
		{"holds nothing", "func f() {}", true},
		{"unused variable", "func f() { x := 1 }", true},
		{"import with a version in its path", "import \"math/rand/v2\"\n\nfunc f() { _ = rand.IntN(1) }", true},
		{"one of two packages of a name", "func f() { _ = template.HTML(\"x\"); _ = rand.Intn(1); _ = rand.Int }", true},
		{"source that gofmt changes", "func g(int) {}\nfunc f() { g(0XFF) }", true},
		{"name of two packages", "func f() { _ = template.New(\"x\") }", false},
		{"name of a later major version too", "func f() { _, _ = json.Marshal(1) }", true},
		{"undeclared name", "func f() { clock.Now() }", false},
		{"package of the standard library without the name", "func f() { log.Info() }", false},
		{"import of another module", "import _ \"golang.org/x/tools/go/analysis\"\n\nfunc f() {}", false},
		{"relative import", "import _ \"./fmt\"\n\nfunc f() {}", false},
		{"syntax error", "func f( {", false},
	} {
		// Never matches, so every invalid example that is checked fails.
		r := rule(t, "message: m\nhint: h\npattern: panic(12345)\n")
		r.Invalid = []Example{{Code: tc.example}}
		if errs := NewTester().Check(r); (len(errs) > 0) != tc.reported {
			t.Errorf("%s: %v", tc.name, errs)
		}
	}
}

func TestIsStd(t *testing.T) {
	for p, want := range map[string]bool{
		"fmt": true, "net/http": true,
		"C": false, "./fmt": false, "example.com/m": false, ".": false,
		"cmd/cgo/internal/testshared/testdata/dep2": false, "runtime/_mkmalloc": false,
		"fmt/..": false, "fmt/../../src/fmt": false, "/fmt": false,
	} {
		if isStd(p) != want {
			t.Errorf("isStd(%q) = %v", p, !want)
		}
	}
}

// go/build looks in the vendor directories above the current directory first
// when that is in a GOPATH.
func TestCheckIgnoresVendoredStandardLibrary(t *testing.T) {
	gopath := t.TempDir()
	dir := filepath.Join(gopath, "src", "m")
	fake := filepath.Join(dir, "vendor", "fmt")
	if err := os.MkdirAll(fake, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(fake, "f.go"), "package fmt\n\nfunc Fake() {}\n"); err != nil {
		t.Fatal(err)
	}
	old := build.Default.GOPATH
	build.Default.GOPATH = gopath
	t.Cleanup(func() { build.Default.GOPATH = old })
	t.Chdir(dir)
	r := rule(t, "message: m\nhint: h\npattern: panic(12345)\n")
	// Type-checks only against the vendored package, so it must be left out.
	for _, ex := range []string{"func f() { fmt.Fake() }", "import \"fmt\"\n\nfunc f() { fmt.Fake() }"} {
		r.Invalid = []Example{{Code: ex}}
		if errs := NewTester().Check(r); len(errs) > 0 {
			t.Errorf("%q used the vendored fmt: %v", ex, errs)
		}
	}
}

func TestNoStandardLibraryWithoutGOROOT(t *testing.T) {
	old := build.Default.GOROOT
	build.Default.GOROOT = ""
	t.Cleanup(func() { build.Default.GOROOT = old })
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "src", "fmt"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	if isStd("fmt") || len(stdPackages()) != 0 {
		t.Error("took a directory of the current one for the standard library")
	}
}

func TestStandardLibraryImportsNothingFromGOPATH(t *testing.T) {
	goroot, gopath := t.TempDir(), t.TempDir()
	for dir, src := range map[string]string{
		filepath.Join(goroot, "src", "p"):    "package p\n\nimport \"evil\"\n\nconst X = evil.X\n",
		filepath.Join(gopath, "src", "evil"): "package evil\n\nconst X = 1\n",
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(filepath.Join(dir, "f.go"), src); err != nil {
			t.Fatal(err)
		}
	}
	oldRoot, oldPath := build.Default.GOROOT, build.Default.GOPATH
	tester := NewTester()
	build.Default.GOROOT, build.Default.GOPATH = goroot, gopath
	t.Cleanup(func() { build.Default.GOROOT, build.Default.GOPATH = oldRoot, oldPath })
	pkg, err := tester.Import("p")
	if tester.failed == nil || err == nil && pkg.Scope().Lookup("X").Type() != types.Typ[types.Invalid] {
		t.Errorf("p was checked against GOPATH: %v", err)
	}
	if build.Default.GOPATH != gopath {
		t.Errorf("GOPATH is %q after an import", build.Default.GOPATH)
	}
}

func TestStandardLibraryBehindALink(t *testing.T) {
	goroot, src := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "fmt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(filepath.Join(src, "fmt", "f.go"), "package fmt\n"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(src, filepath.Join(goroot, "src")); err != nil {
		t.Skip(err)
	}
	old := build.Default.GOROOT
	build.Default.GOROOT = goroot
	t.Cleanup(func() { build.Default.GOROOT = old })
	if got := stdPackages()["fmt"]; !slices.Equal(got, []string{"fmt"}) {
		t.Errorf("fmt: %q", got)
	}
}

// A candidate for a name that does not load says nothing when another fits.
func TestCandidateThatDoesNotLoad(t *testing.T) {
	goroot := t.TempDir()
	for dir, src := range map[string]string{"a/p": "package p\n\nfunc F() {}\n", "bb/p": "package p\n\nimport \"missing\"\n"} {
		full := filepath.Join(goroot, "src", filepath.FromSlash(dir))
		if err := os.MkdirAll(full, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := writeFile(filepath.Join(full, "p.go"), src); err != nil {
			t.Fatal(err)
		}
	}
	old := build.Default.GOROOT
	tester := NewTester()
	build.Default.GOROOT = goroot
	t.Cleanup(func() { build.Default.GOROOT = old })
	if got := tester.stdPackage("p", map[string]bool{"F": true}); got != "a/p" || tester.failed != nil {
		t.Errorf("%q, %v", got, tester.failed)
	}
	if got := tester.stdPackage("p", map[string]bool{"G": true}); got != "" || tester.failed == nil {
		t.Errorf("nothing fits: %q, %v", got, tester.failed)
	}
}

func TestLoadRefusesASecondDocument(t *testing.T) {
	const one = "message: m\nhint: h\npattern: f()\n"
	for text, want := range map[string]string{
		one + "---\n" + one: ":5: a second YAML document",
		one + "---\n":       "",
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, text); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", text, err, want)
		}
	}
}
