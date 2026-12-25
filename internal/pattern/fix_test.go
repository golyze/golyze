package pattern

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fixAll applies the fixes of a rule to a source until none is left, and
// returns the code without its package clause and imports, and why the last
// findings have no fix.
func fixAll(t *testing.T, r *Rule, src string) (string, string) {
	t.Helper()
	opts, err := r.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	code := src
	for range maxFixes {
		res, err := testTester().run(r, src, opts)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		files, noFix, err := applyFixes(res.text, res.findings)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			why := ""
			if noFix != nil {
				why = noFix.Error()
			}
			return snippet(src, code), why
		}
		src = string(files[0].After)
	}
	t.Fatalf("the fixes do not end:\n%s", src)
	return "", ""
}

// testTester is one for all tests, since the standard library takes long to load.
var testTester = sync.OnceValue(NewTester)

const (
	double = "pattern: double($x)\nfix: $x + $x\n"
	locks  = "pattern: |\n  $m.Lock()\n  $*body\n  $m.Unlock()\nfix: |\n  with($m, func() {\n    $*body\n  })\n"
	plain  = "pattern: from($*a)\nfix: to($*a)\n"
	first  = "pattern: from($x, $*rest)\nfix: to($*rest, $x)\n"
)

func TestFix(t *testing.T) {
	for _, tc := range []struct{ name, rule, src, want string }{
		{"arguments", "pattern: log.Println($*args)\nfix: log.Print($*args)\n", `func f(b int) { log.Println("a", b); log.Println() }`, `func f(b int) { log.Print("a", b); log.Print() }`},
		{"parentheses inside", "pattern: twice($x)\nfix: $x * 2\n", "func f(a, b int) { g(twice(a+b), twice(a*b), twice(-a), twice(a)) }", "func f(a, b int) { g((a+b)*2, a*b*2, -a*2, a*2) }"},
		{"parentheses around", double, "func f(a int) { g(double(a)*3, 3-double(a), double(a)-3, -double(a), (double(a)), double(a) == 1) }", "func f(a int) { g((a+a)*3, 3-(a+a), a+a-3, -(a + a), (a + a), a+a == 1) }"},
		{"parentheses around what a metavariable alone gives", "pattern: id($x)\nfix: $x\n", "func f(a, b int) { g(id(a+b)*3, id(a), id(&a).b, id(*a).b, id(a.b).c, id(a+b)[0]) }", "func f(a, b int) { g((a+b)*3, a, (&a).b, (*a).b, a.b.c, (a + b)[0]) }"},
		{"nested", double, "func f(a int) { g(double(double(a))) }", "func f(a int) { g(a + a + (a + a)) }"},
		{"operators that would join", "pattern: neg($x)\nfix: -$x\n", "func f(a int) { g(a-neg(a), neg(-a), a<neg(a)) }", "func f(a int) { g(a - -a, - -a, a < -a) }"},
		{"a composite literal in a condition", "pattern: mk($x)\nfix: 'T{$x}'\n", "func f() { if mk(1) == t { }; for range mk(2).list { }; if g(mk(3)) { }; switch x := mk(4); x { } }", "func f() {\n\tif (T{1}) == t {\n\t}\n\tfor range (T{2}).list {\n\t}\n\tif g(T{3}) {\n\t}\n\tswitch x := (T{4}); x {\n\t}\n}"},
		{"a literal with a type of its own in a condition", "pattern: mk($x)\nfix: '[]int{$x}'\n", "func f() { for range mk(2) { } }", "func f() {\n\tfor range []int{2} {\n\t}\n}"},
		{"a conversion to a pointer", "pattern: conv[$t]($x)\nfix: $t($x)\n", "func f(p any) { g(conv[*int](p), conv[int](p), conv[func()](p), conv[[]int](p)) }", "func f(p any) { g((*int)(p), int(p), (func())(p), []int(p)) }"},
		{"an empty list", first, "func f() { from(1); from(1, 2); from(1, 2, 3) }", "func f() { to(1); to(2, 1); to(2, 3, 1) }"},
		{"an empty list at the end", "pattern: from($x, $*rest)\nfix: to($x, $*rest)\n", "func f() { from(1); from(1, 2) }", "func f() { to(1); to(1, 2) }"},
		{"two empty lists", "pattern: from($*a)(0, $*b)\nfix: to($*a, $*b)\n", "func f() { from()(0); from(1)(0); from()(0, 2); from(1)(0, 2) }", "func f() { to(); to(1); to(2); to(1, 2) }"},
		{"an empty list before a trailing comma", "pattern: from($*a)\nfix: |\n  to(\n    $*a,\n  )\n", "func f() { from() }", "func f() {\n\tto()\n}"},
		{"a spread argument", plain, "func f(xs []int) { from(xs...); from(1, xs...) }", "func f(xs []int) { to(xs...); to(1, xs...) }"},
		{"a spread that the pattern has", "pattern: from($x...)\nfix: to($x...)\n", "func f(xs []int) { from(xs...) }", "func f(xs []int) { to(xs...) }"},
		{"a spread argument that the fix leaves out", "pattern: from($x, $*_)\nfix: to($x)\n", "func f(xs []int) { from(1, xs...) }", "func f(xs []int) { to(1) }"},
		{"two pairs of the same mutex", "pattern: |\n  $m.Lock()\n  $*b\n  $m.Unlock()\nfix: |\n  $m.RLock()\n  $*b\n  $m.RUnlock()\n", "func f() { m.Lock(); a(); m.Unlock(); b(); m.Lock(); c(); m.Unlock() }", "func f() {\n\tm.RLock()\n\ta()\n\tm.RUnlock()\n\tb()\n\tm.RLock()\n\tc()\n\tm.RUnlock()\n}"},
		{"statements up to the end of the block", "pattern: |\n  $x := open()\n  $*a\n  close($x)\n  $*b\nfix: |\n  $x := begin()\n  $*a\n  end($x)\n  $*b\n", "func f() { x := open(); a(); close(x); b(); close(x) }", "func f() {\n\tx := begin()\n\ta()\n\tend(x)\n\tb()\n\tclose(x)\n}"},
		{"statements from the start of the block", "pattern: |\n  $*a\n  commit()\nfix: |\n  $*a\n  done()\n", "func f() { a(); commit(); b(); commit(); c() }", "func f() {\n\ta()\n\tdone()\n\tb()\n\tdone()\n\tc()\n}"},
		{"two spread arguments", "pattern: from(in($*a), $*b)\nfix: to(in($*a), $*b)\n", "func f(xs, ys []any) { from(in(xs...), ys...); from(in(xs), ys...); from(in(xs...), ys) }", "func f(xs, ys []any) { to(in(xs...), ys...); to(in(xs), ys...); to(in(xs...), ys) }"},
		{"a function at the end of a longer type", "pattern: conv[$t]($x)\nfix: '[]$t($x)'\n", "func f(p any) { g(conv[func()](p), conv[int](p)) }", "func f(p any) { g([](func())(p), []int(p)) }"},
		{"a type inside a conversion", "pattern: Old\nfix: func()\n", "func f(p any) { g([]Old(p), map[int][]Old{}) }", "func f(p any) { g([](func())(p), map[int][]func(){}) }"},
		{"a function as the result of a function", "pattern: conv[$t]($x)\nfix: func() $t($x)\n", "func f(p any) { g(conv[func()](p), conv[[]func()](p), conv[int](p)) }", "func f(p any) { g((func() func())(p), (func() []func())(p), (func() int)(p)) }"},
		{"a function among results", "pattern: conv[$t]($x)\nfix: '[]func() (int, $t)($x)'\n", "func f(p any) { g(conv[func()](p)) }", "func f(p any) { g([]func() (int, func())(p)) }"},
		{"a function in an element of a result", "pattern: conv[$t]($x)\nfix: '[]func() []$t($x)'\n", "func f(p any) { g(conv[func()](p)) }", "func f(p any) { g([]func() [](func())(p)) }"},
		{"a function with a result of its own", "pattern: conv[$t]($x)\nfix: '[]func() $t($x)'\n", "func f(p any) { g(conv[func() error](p)) }", "func f(p any) { g([]func() func() error(p)) }"},
		{"a generic literal", "pattern: mk($x)\nfix: 'Set[int]{$x}'\n", "func f() {\n\tif mk(1).ok() {\n\t}\n\tif mk(2) == t {\n\t}\n\tfor _, x := range all(mk(3)) {\n\t}\n}", "func f() {\n\tif (Set[int]{1}).ok() {\n\t}\n\tif (Set[int]{2}) == t {\n\t}\n\tfor _, x := range all(Set[int]{3}) {\n\t}\n}"},
		{"a comment after the last statement and code after the match", "pattern: 'if true { $*b }'\nfix: $*b\n", "func f() {\n\tif true {\n\t\ta() // why\n\t}; g()\n}", "func f() {\n\ta() // why\n\tg()\n}"},
		{"a comment in a list at the end and code after the match", "pattern: |\n  $*b\n  commit()\nfix: |\n  done()\n  $*b\n", "func f() {\n\ta() // why\n\tcommit(); g()\n}", "func f() {\n\tdone()\n\ta() // why\n\tg()\n}"},
		{"a comment before an empty list at the end", "pattern: |\n  commit()\n  $*r\nfix: |\n  done() // why\n  $*r\n", "func f() { commit() }", "func f() {\n\tdone() // why\n}"},
		{"an empty list in a function", "pattern: |\n  a()\n  $*r\nfix: |\n  var h func() = func() { $*r; b() }\n  h()\n", "func f() { a() }", "func f() {\n\tvar h func() = func() { b() }\n\th()\n}"},
		{"an empty list first", "pattern: |\n  $*a\n  commit()\nfix: |\n  $*a\n  done()\n", "func f() { commit() }", "func f() { done() }"},
		{"an empty list first before others", "pattern: |\n  $*a\n  x()\n  $*b\n  y()\nfix: |\n  $*a\n  $*b\n  z()\n", "func f() { x(); y() }", "func f() { z() }"},
		{"empty lists last", "pattern: |\n  y()\n  $*a\n  x()\n  $*b\nfix: |\n  z()\n  $*a\n  $*b\n", "func f() { y(); x() }", "func f() {\n\tz()\n}"},
		{"nothing is left", "pattern: |\n  $m.Lock()\n  $*b\n  $m.Unlock()\nfix: $*b\n", "func f(m M) {\n\tg()\n\tm.Lock()\n\tm.Unlock()\n}", "func f(m M) {\n\tg()\n\n}"},
		{"nothing is left of a statement", "pattern: 'if true { $*b }'\nfix: $*b\n", "func f() {\n\tif true {\n\t}\n\tg()\n}", "func f() {\n\n\tg()\n}"},
		{"a list up to the end in a function", "pattern: |\n  start()\n  $*r\nfix: |\n  run(func() { $*r })\n", "func f() { start(); a(); b() }", "func f() { run(func() { a(); b() }) }"},
		{"a receive in a select", "pattern: <-$c.old\nfix: <-$c.new\n", "func f(a, b T) { select { case <-a.old: case x := <-b.old: } }", "func f(a, b T) {\n\tselect {\n\tcase <-a.new:\n\tcase x := <-b.new:\n\t}\n}"},
		{"a spread after a list without a name", "pattern: from($*a, $*_)\nfix: to($*a)\n", "func f(xs []any) { from(1, xs...) }", "func f(xs []any) { to(1, xs...) }"},
		{"a spread before a list without a name", "pattern: from($*a, $x, $*_)\nfix: to($x)\n", "func f(xs []any) { from(1, 2, xs...) }", "func f(xs []any) { to(xs...) }"},
		{"a spread at each place", "pattern: from(in($*a), $*a)\nfix: to($*a)\n", "func f(xs []any) { from(in(xs...), xs...) }", "func f(xs []any) { to(xs...) }"},
		{"an element with a key", "pattern: Ints{$*x}\nfix: Nums{$*x}\n", "var x = Ints{1: 2 + 3, 4}", "var x = Nums{1: 2 + 3, 4}"},
		{"a pattern that matches any node, the file too", "pattern: $x\nhas: [f()]\nfix: g()\n", "func a() { f() }", "func a() { g() }"},
		{"a conversion to a type that ends with a function", "pattern: conv[$t]($x)\nfix: $t($x)\n", "func f(p any) { g(conv[[]func()](p), conv[map[int]func()](p)) }", "func f(p any) { g(([]func())(p), (map[int]func())(p)) }"},
		{"layout of the arguments", plain, "func f() {\n\tfrom(\n\t\t1,   // one\n\t\t0xFF)\n}", "func f() {\n\tto(1, // one\n\t\t0xFF)\n}"},
		{"several statements", "pattern: |\n  $m.Lock()\n  $m.Unlock()\nfix: $m.Sync()\n", "func f(m, n T) { a(); m.Lock(); m.Unlock(); b(); n.Lock(); n.Unlock(); c() }", "func f(m, n T) {\n\ta()\n\tm.Sync()\n\tb()\n\tn.Sync()\n\tc()\n}"},
		{"statements in a list, with their comments", locks, "func f(m T) {\n\tm.Lock()\n\t// before\n\ta() // after a\n\tb() // after b\n\tm.Unlock() // out\n}", "func f(m T) {\n\twith(m, func() {\n\t\t// before\n\t\ta() // after a\n\t\tb() // after b\n\t}) // out\n}"},
		{"no statements in a list", locks, "func f(m T) {\n\tm.Lock()\n\tm.Unlock()\n}", "func f(m T) {\n\twith(m, func() {\n\t})\n}"},
		{"a comment after the last statement and code on the same line", "pattern: 'for { $*b }'\nfix: 'loop(func() { $*b })'\n", "func f() {\n\tfor {\n\t\ta() // why\n\t}\n}", "func f() {\n\tloop(func() {\n\t\ta() // why\n\t})\n}"},
		{"statements for a call", "pattern: fail($x)\nfix: |\n  log.Print($x)\n  return\n", "func f() { if c { fail(1) } }", "func f() {\n\tif c {\n\t\tlog.Print(1)\n\t\treturn\n\t}\n}"},
		{"a comment of the fix", "pattern: fail($x)\nfix: |\n  // $x failed.\n  stop($x) // for good\n", "func f() { fail(1) }", "func f() { // $x failed.\n\tstop(1) // for good\n}"},
		{"a string of the fix", "pattern: fail($x)\nfix: 'stop(\"$x\", $x)'\n", "func f() { fail(1) }", "func f() { stop(\"$x\", 1) }"},
		{"a statement in a header", "pattern: $i = $i + 1\nfix: $i++\n", "func f() { for i := 0; i < 3; i = i + 1 { } }", "func f() {\n\tfor i := 0; i < 3; i++ {\n\t}\n}"},
		{"a declaration", "pattern: 'func $f($*p) error { $*b }'\nnot-has: [begin()]\nfix: |\n  func $f($*p) error {\n    begin()\n    $*b\n  }\n", "// F is it.\nfunc F(a, b int, c ...string) error { return nil }\n\nfunc G() error { return nil }", "// F is it.\nfunc F(a, b int, c ...string) error {\n\tbegin()\n\treturn nil\n}\n\nfunc G() error {\n\tbegin()\n\treturn nil\n}"},
		{"a method name", "pattern: $x.$m().Old()\nfix: $x.New().$m()\n", "func f(a T) { a.b.C().Old() }", "func f(a T) { a.b.New().C() }"},
		{"a raw string", plain, "func f() {\n\tif c {\n\t\tfrom(`a\n  b`)\n\t}\n}", "func f() {\n\tif c {\n\t\tto(`a\n  b`)\n\t}\n}"},
		{"a word before a parenthesis that goes", "pattern: ($x)\nfix: $x\n", "func f() int { return(1) }", "func f() int { return 1 }"},
		{"an operand of defer", plain, "func f() { defer from(1); go from(2) }", "func f() { defer to(1); go to(2) }"},
		{"an else", "pattern: 'if $c { a() }'\nfix: 'if $c { b() }'\n", "func f() { if x { } else if y { a() } }", "func f() {\n\tif x {\n\t} else if y {\n\t\tb()\n\t}\n}"},
		{"several statements in clause bodies", "pattern: |\n  $m.Lock()\n  $m.Unlock()\nfix: $m.Sync()\n", "func f(m T, k int, c chan int) {\n\tswitch k {\n\tcase 1:\n\t\ta()\n\t\tm.Lock()\n\t\tm.Unlock()\n\t}\n\tselect {\n\tcase <-c:\n\t\tm.Lock()\n\t\tm.Unlock()\n\tdefault:\n\t\tm.Lock()\n\t\tm.Unlock()\n\t}\n}", "func f(m T, k int, c chan int) {\n\tswitch k {\n\tcase 1:\n\t\ta()\n\t\tm.Sync()\n\t}\n\tselect {\n\tcase <-c:\n\t\tm.Sync()\n\tdefault:\n\t\tm.Sync()\n\t}\n}"},
		{"a statement for a metavariable alone", "pattern: 'if true { $s }'\nfix: $s\n", "func f(n int) {\n\tif true {\n\t\tn++\n\t}\n}", "func f(n int) {\n\tn++\n}"},
		{"a statement for a metavariable in a function", "pattern: 'if true { $s }'\nfix: func() { $s }()\n", "func f(n int) {\n\tif true {\n\t\tn = 1\n\t}\n}", "func f(n int) {\n\tfunc() { n = 1 }()\n}"},
		{"a statement out of the function of a call", "pattern: run(func() { $s })\nfix: $s\n", "func f(n int) { run(func() { n++ }) }", "func f(n int) { n++ }"},
		{"a declaration at package level and in a function", "pattern: var $x = old($v)\nfix: var $x = new($v)\n", "var a = old(1)\n\nfunc f() { var b = old(2) }", "var a = new(1)\n\nfunc f() { var b = new(2) }"},
		{"statements for a declaration in a function", "pattern: var $x = $v\nfix: $x := $v\n", "func f() { var a = 1 }", "func f() { a := 1 }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := fixAll(t, rule(t, "message: m\nhint: h\n"+tc.rule), tc.src)
			if got != tc.want || why != "" {
				t.Errorf("got %s\n%s\nwant\n%s", why, got, tc.want)
			}
		})
	}
}

func TestNoFix(t *testing.T) {
	for _, tc := range []struct{ name, rule, src, why string }{
		{"a comment would go", plain, "func f() {\n\tfrom(1 /* one */)\n}", "delete the comment \"/* one */\""},
		{"a comment of statements would go", "pattern: |\n  a()\n  b()\nfix: ab()\n", "func f() {\n\ta() // why\n\tb()\n}", "delete the comment \"// why\""},
		{"a suppression would go", "pattern: |\n  a()\n  b()\nfix: ab()\n", "func f() {\n\ta()\n\t//golyze:ignore x/y why\n\tb()\n}", "delete the comment"},
		{"statements for a call in an expression", "pattern: fail($x)\nfix: |\n  a($x)\n  b()\n", "func f() { g(fail(1)) }", "part of a CallExpr"},
		{"a spread that is not last", first, "func f(xs []int) { from(1, xs...) }", "only the last argument"},
		{"a spread at the first place only", "pattern: from(in($*a), $*a)\nfix: to($*a)\n", "func f(xs []any) { from(in(xs...), xs) }", "only some of its places"},
		{"a spread at the last place only", "pattern: from(in($*a), $*a)\nfix: to($*a)\n", "func f(xs []any) { from(in(xs), xs...) }", "only some of its places"},
		{"an element with a key in an operation", "pattern: Ints{$x}\nfix: Ints{$x * 2}\n", "var x = Ints{0: a + 3}", "cannot stand"},
		{"parentheses that gofmt drops", "pattern: conv[$t]($x)\nfix: '[]func() $t($x)'\n", "func f(p any) { g(conv[func()](p)) }", "gofmt would drop"},
		{"parentheses of the match that gofmt drops", "pattern: conv[$t]($x)\nfix: '[]func() $t($x)'\n", "func f(p any) { g(conv[(func())](p)) }", "gofmt would drop"},
		{"a generic literal in a header", "pattern: mk($x)\nfix: 'Set[int]{$x}'\n", "func f() { for range mk(2) { } }", "gofmt would drop"},
		{"a call in place of a receive in a select", "pattern: <-$c\nfix: recv($c)\n", "func f() { select { case <-c: } }", "cannot stand"},
		{"a call in place of a received value in a select", "pattern: <-$c\nfix: recv($c)\n", "func f() { select { case x := <-c: } }", "cannot stand"},
		{"an operation as a statement", "pattern: double($x)\nfix: $x + $x\n", "func f() { double(1) }", "cannot stand"},
		{"a comment in a header", "pattern: next($x)\nfix: |\n  $x++ // why\n", "func f() { for ; ; next(i) { } }", "around it is not Go code"},
		{"a comment of two lines in a header", "pattern: next($x)\nfix: |\n  $x++ /* a\n  b */\n", "func f() { for ; ; next(i) { } }", "around it is not Go code"},
		{"an assignment in a type switch", "pattern: $a := $b\nfix: $a = $b\n", "func f() { switch v := x.(type) { } }", "around it is not Go code"},
		{"a comment in the case of a select", "pattern: $c <- $v\nfix: |\n  $c <- wrap($v) // why\n", "func f() { select { case c <- 1: } }", "around it is not Go code"},
		{"a comment before an else", "pattern: '{ panic($x) }'\nfix: |\n  {\n    stop($x)\n  } // why\n", "func f() { if c { panic(1) } else { } }", "around it is not Go code"},
		{"a value in parentheses that is assigned to", "pattern: $x.Name\nfix: $x.GetName()\n", "func f(p T) { (p.Name) = 1 }", "cannot stand"},
		{"a generic literal in parentheses in a header", "pattern: mk($x)\nfix: 'Set[int]{$x}'\n", "func f() { switch { case true: for range (mk(2)) { } } }", "gofmt would drop"},
		{"parentheses in the fix that gofmt drops", "pattern: conv[$t]($x)\nfix: 'map[int]func() ($t)($x)'\n", "func f(p any) { g(conv[[]func()](p)) }", "gofmt would drop"},
		{"parentheses around the match that gofmt drops", "pattern: Old\nfix: func()\n", "func f(p any) { g([]func() Old(p)) }", "gofmt would drop"},
		{"the length of an array that has none", "pattern: '[$n]int{1}'\nfix: make([]int, $n)\n", "var x = [...]int{1}", "cannot stand"},
		{"a spread of a literal argument", "pattern: from(xs)\nfix: to(xs)\n", "func f(xs []int) { from(xs...) }", "`...`"},
		{"a pattern with a spread and a call without", "pattern: from($x...)\nfix: to($x...)\n", "func f(xs []int) { from(xs) }", "`...`"},
		{"an empty list before a spread", "pattern: from($*x)\nfix: to(1, $*x...)\n", "func f() { from() }", "is empty"},
		{"an alias", "pattern: type $t $u\nfix: 'type $t struct{ $u }'\n", "func f() { type a = b }", "`=`"},
		{"an expression for a name", "pattern: call($x, $m)\nfix: $x.$m()\n", "func f() { call(a, b+c) }", "cannot stand in the place of $m"},
		{"no call for defer", "pattern: from($x)\nfix: $x\n", "func f() { defer from(a) }", "an Ident cannot stand"},
		{"two statements in a header", "pattern: $i = $i + 1\nfix: |\n  $i++\n  a()\n", "func f() { for i := 0; i < 3; i = i + 1 { } }", "ForStmt"},
		{"an else that needs braces", "pattern: 'if $c { a() }'\nfix: b($c)\n", "func f() { if x { } else if y { a() } }", "IfStmt"},
		{"nothing to change", "pattern: from($x)\nfix: from($x)\n", "func f() { from(1) }", "changes nothing"},
		{"conditions that hold beyond the first end", "pattern: |\n  a()\n  $*x\n  b()\nhas: [c()]\nfix: ab()\n", "func f() { a(); b(); c(); b() }", "beyond the first end"},
		{"statements for a declaration at package level", "pattern: var $x = $v\nfix: $x := $v\n", "var a = 1", "not Go code"},
		{"a key and its value", "pattern: 'A: $x'\nfix: $x\n", "var a = [...]int{A: 1}", "no key and its value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := fixAll(t, rule(t, "message: m\nhint: h\n"+tc.rule), tc.src)
			if !sameCode(got, tc.src) || !strings.Contains(why, tc.why) || why == "" {
				t.Errorf("got %q, want %q\n%s", why, tc.why, got)
			}
		})
	}
}

// A rule reports the same with a fix as without.
func TestFixKeepsFindings(t *testing.T) {
	src := `func f(m, n T) { m.Lock(); a(); n.Lock(); n.Unlock(); m.Unlock(); { n.Lock(); m.Unlock() } }
func g(xs []int) { from(xs...); from(xs); from() }`
	for _, tc := range []string{
		"message: '{m}'\nhint: h\npattern: |\n  $m.Lock()\n  $*x\n  $m.Unlock()\n",
		"message: '{m}'\nhint: h\npattern: |\n  $m.Lock()\n  $*x\n  $m.Unlock()\nnot-has: ['a()']\n",
		"message: '{m}'\nhint: h\npattern: |\n  $m.Lock()\n  $*x\n  $m.Unlock()\nwhere:\n  m: { text: n }\n",
		"message: 'm {x}'\nhint: h\npattern: from($*x)\n",
	} {
		without, err := testTester().Run(rule(t, tc), src, nil)
		if err != nil {
			t.Fatal(err)
		}
		fix := "fix: done($*x)\n"
		if strings.Contains(tc, "Lock") {
			fix = "fix: 'done(func() { $*x })'\n"
		}
		with, err := testTester().Run(rule(t, tc+fix), src, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a, b := strings.Join(messages(without), "|"), strings.Join(messages(with), "|"); a != b {
			t.Errorf("%s\nwithout a fix %q, with one %q", tc, a, b)
		}
	}
}

func TestFixErrors(t *testing.T) {
	const head = "message: m\nhint: h\n"
	for _, tc := range []struct{ name, rule, want string }{
		{"unknown metavariable", "pattern: f($x)\nfix: g($y)\n", "fix: $y is not a metavariable of the pattern"},
		{"metavariable of has", "pattern: f($x)\nhas: ['g($y)']\nfix: g($y)\n", "fix: $y is not a metavariable of the pattern"},
		{"no name", "pattern: f($_)\nfix: g($_)\n", "fix: $_ is not bound"},
		{"no name for a list", "pattern: f($*_)\nfix: g($*_)\n", "fix: $*_ is not bound"},
		{"a list for one", "pattern: f($x)\nfix: g($*x)\n", "fix: $*x is one expression in the pattern, and a list of expressions in the fix"},
		{"one for a list", "pattern: f($*x)\nfix: g($x)\n", "fix: $x is a list of expressions in the pattern, and one expression in the fix"},
		{"statements as arguments", "pattern: 'for { $*b }'\nfix: g($*b)\n", "fix: $*b is a list of statements in the pattern, and a list of expressions in the fix"},
		{"a list in an operation", "pattern: f($*x)\nfix: $*x + 1\n", "fix: $*x stands where one expression belongs"},
		{"empty", "pattern: f()\nfix: ''\n", "fix: the code is empty"},
		{"a comment only", "pattern: f()\nfix: // gone\n", "fix: the code is empty"},
		{"no Go", "pattern: f()\nfix: 'g('\n", "fix: not Go code"},
		{"a key and its value", "pattern: '\"a\": $x'\nfix: '\"b\": $x'\n", "fix: golyze replaces no key and its value"},
		{"code around the wrapper", "pattern: f()\nfix: '}; func h() {'\n", "fix: not Go statements"},
		{"a declaration for an expression", "pattern: f()\nfix: 'func g() {}'\n", "fix: not Go code"},
		{"a call for a declaration", "pattern: 'func $f() {}'\nfix: g()\n", "fix: not Go code"},
		{"two declarations", "pattern: 'func $f() {}'\nfix: |\n  func $f() {}\n  func g() {}\n", "not one declaration"},
		{"a dollar", "pattern: f()\nfix: g($)\n", "fix: a $ without a name"},
		{"a metavariable in a name", "pattern: f($a)\nfix: tmp$a()\n", "fix: $a follows a name without a space"},
		{"safety", "pattern: f()\nfix: g()\nfix-safety: yes\n", `fix-safety: "yes" is neither safe nor suggestion`},
		{"safety without a fix", "pattern: f()\nfix-safety: safe\n", "fix-safety needs the key fix"},
		{"fixed without a fix", "pattern: f()\nexamples:\n  invalid: [{ code: a, fixed: b }]\n", "examples: invalid[0]: fixed needs the key fix"},
		{"unknown key of an example", "pattern: f()\nfix: g()\nexamples:\n  invalid: [{ code: a, fix: b }]\n", "line 6: an invalid example has the keys code and fixed, not \"fix\""},
		{"no code", "pattern: f()\nfix: g()\nexamples:\n  invalid: [{ fixed: b }]\n", "line 6: the example has no code"},
		{"no fixed code", "pattern: f()\nfix: g()\nexamples:\n  invalid: [{ code: a, fixed: '' }]\n", "line 6: fixed is empty"},
	} {
		p := filepath.Join(t.TempDir(), "r.yaml")
		if err := writeFile(p, head+tc.rule); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadFile(p); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.name, err, tc.want)
		}
	}
}

func TestFixedExamples(t *testing.T) {
	const head = "message: m\nhint: h\npattern: log.Println($*args)\nfix: log.Print($*args)\nexamples:\n  valid: ['func f() {}']\n  invalid:\n"
	for _, tc := range []struct{ name, examples, want string }{
		{"as it says", "    - { code: 'func f() { log.Println(1) }', fixed: 'func f() { log.Print(1) }' }\n", ""},
		{"in another layout", "    - { code: 'func f() { log.Println(1) }', fixed: \"func f() {\\n  log.Print(\\n    1,\\n  )\\n}\" }\n", ""},
		{"one of them is plain", "    - 'func f() { log.Println() }'\n    - { code: 'func f() { log.Println(1) }', fixed: 'func f() { log.Print(1) }' }\n", ""},
		{"a whole file", "    - code: \"package a\\n\\nimport \\\"log\\\"\\n\\nfunc f() { log.Println(1) }\\n\"\n      fixed: \"package a\\n\\nfunc f() { log.Print(1) }\\n\"\n", ""},
		{"wrong", "    - { code: 'func f() { log.Println(1) }', fixed: 'func f() { log.Printf(1) }' }\n", "local/r: invalid[0] is fixed to:\n    func f() { log.Print(1) }\n  and not to:\n    func f() { log.Printf(1) }"},
		{"not fixed", "    - { code: \"func f() {\\n  log.Println(1 /* a */)\\n}\", fixed: 'func f() { log.Print(1) }' }\n", "a finding is left without a fix: it would delete the comment \"/* a */\""},
	} {
		r := rule(t, head+tc.examples)
		for name, errs := range map[string][]error{"Test": testTester().Test(r), "Check": testTester().Check(r)} {
			got := ""
			for _, err := range errs {
				got += err.Error()
			}
			if tc.want == "" && got != "" || !strings.Contains(got, tc.want) {
				t.Errorf("%s, %s: got\n%s\nwant\n%s", tc.name, name, got, tc.want)
			}
		}
	}
	plain := rule(t, head+"    - 'func f() { log.Println(1) }'\n")
	if errs := testTester().Check(plain); len(errs) > 0 {
		t.Errorf("golyze run asks for an example with fixed: %v", errs)
	}
	if errs := testTester().Test(plain); len(errs) != 1 || !strings.Contains(errs[0].Error(), "has a fix, so it needs") {
		t.Errorf("no example with fixed: %v", errs)
	}
	// Each fix gives the rule something to fix.
	r := rule(t, "message: m\nhint: h\npattern: f($x)\nfix: f(g($x))\nexamples:\n  valid: ['func a() {}']\n  invalid: [{ code: 'func b() { f(1) }', fixed: 'func b() { f(g(1)) }' }]\n")
	if errs := testTester().Test(r); len(errs) != 1 || !strings.Contains(errs[0].Error(), "after 10 fixes") {
		t.Errorf("a fix without an end: %v", errs)
	}
}

// A match that cannot be replaced keeps its finding, and the others are fixed.
func TestFixOnlyWhereItCanStand(t *testing.T) {
	for _, tc := range []struct{ name, rule, src, want, why string }{
		{"a send in a select", "pattern: $c <- $v\nfix: send($c, $v)\n", "func f() {\n\tc <- 1\n\tselect {\n\tcase c <- 2:\n\t}\n}", "func f() {\n\tsend(c, 1)\n\tselect {\n\tcase c <- 2:\n\t}\n}", "in a CommClause"},
		{"what is assigned to", "pattern: $x.Name\nfix: $x.GetName()\n", "func f(p, q T) {\n\tp.Name = q.Name\n\tp.Name++\n\tfor p.Name = range q {\n\t}\n}", "func f(p, q T) {\n\tp.Name = q.GetName()\n\tp.Name++\n\tfor p.Name = range q {\n\t}\n}", "a CallExpr cannot stand"},
		{"a value without its assignment", "pattern: _ = $x\nfix: $x\n", "func f() {\n\t_ = g()\n\t_ = a + b\n}", "func f() {\n\tg()\n\t_ = a + b\n}", "cannot stand as a statement"},
		{"a value without its statements", "pattern: |\n  $x := $y\n  _ = $x\nfix: $y\n", "func f() {\n\ta := 1\n\t_ = a\n}", "func f() {\n\ta := 1\n\t_ = a\n}", "cannot stand as a statement"},
		{"what has its address taken", "pattern: $x.Name\nfix: $x.GetName()\n", "func f(p T) { g(&p.Name, p.Name) }", "func f(p T) { g(&p.Name, p.GetName()) }", "a CallExpr cannot stand"},
		{"a statement in the place of an expression", "pattern: 'if true { $s }'\nfix: g($s)\n", "func f(n int) {\n\tif true {\n\t\tn++\n\t}\n}", "func f(n int) {\n\tif true {\n\t\tn++\n\t}\n}", "an IncDecStmt cannot stand in the place of $s"},
		{"a block in the header of a loop", "pattern: |\n  $s\n  for $c { $*b }\nfix: |\n  for $s; $c; { $*b }\n", "func f() {\n\t{\n\t\tg()\n\t}\n\tfor cond() {\n\t\th()\n\t}\n}", "func f() {\n\t{\n\t\tg()\n\t}\n\tfor cond() {\n\t\th()\n\t}\n}", "a BlockStmt cannot stand in the place of $s"},
		{"an assignment as the communication of a clause", "pattern: 'if true { $s }'\nfix: |\n  select {\n  case $s:\n  }\n", "func f(n int) {\n\tif true {\n\t\tn = 2\n\t}\n}", "func f(n int) {\n\tif true {\n\t\tn = 2\n\t}\n}", "an AssignStmt cannot stand in the place of $s"},
		{"an address of a metavariable", "pattern: ptr($x)\nfix: '&$x'\n", "func f(v T) { g(ptr(v), ptr(1), ptr(T{})) }", "func f(v T) { g(&v, ptr(1), &T{}) }", "cannot stand in the place of $x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := fixAll(t, rule(t, "message: m\nhint: h\n"+tc.rule), tc.src)
			if strings.TrimSpace(got) != tc.want || !strings.Contains(why, tc.why) {
				t.Errorf("got %s\n%s\nwant %s\n%s", why, got, tc.why, tc.want)
			}
		})
	}
}

// The search for the statements to replace must not start again at each one.
func TestFixInALongBlock(t *testing.T) {
	r := rule(t, "message: m\nhint: h\npattern: |\n  $*a\n  commit()\nfix: |\n  $*a\n  done()\n")
	src := "func f() {\n\tcommit()\n" + strings.Repeat("\tx = 1\n", 4000) + "}"
	opts, err := r.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if res, err := testTester().run(r, src, opts); err != nil || len(res.findings) != 1 {
		t.Fatal(err, len(res.findings))
	}
	// It takes well under a second, and took two minutes.
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %s", took)
	}
}
