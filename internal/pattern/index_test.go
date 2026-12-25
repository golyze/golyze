package pattern

import (
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

const indexSource = `package p

import (
	. "strings"
	"sync"
	clock "time"
)

type number interface{ ~int | ~float64 }

func conv[T number](x T) T    { return x }
func pair[A, B any](a A, b B) {}
func handler() func()         { return func() {} }

type embedded struct{ sync.Mutex }

func calls(c, d embedded) {
	_ = clock.Now()
	_ = (clock.Now)()
	_ = conv[int](1)
	_ = conv(2)
	pair[int, string](1, "")
	handler()()
	func() {}()
	_ = []byte("a")
	_ = Contains("a", "b")
	c.Lock()
	defer c.Unlock()
	go c.Lock()
	t := clock.Now()
	a, b := clock.Now(), clock.Now()
	_, _, _ = t, a, b
	{
		d.Lock()
		c.Lock()
		if TrimSpace("") == "" {
			d.Unlock()
		}
		c.Unlock()
		d.Unlock()
	}
	switch {
	case true:
		c.Lock()
		c.Unlock()
	}
	var ch chan int
	select {
	case <-ch:
		d.Lock()
		d.Unlock()
	default:
		t := clock.Now()
		_ = t
	}
	Now := func() {}
	Now()
}
`

// TestIndexHidesNoMatch checks that a rule finds the same through the index
// as by trying every node of its pattern's type.
func TestIndexHidesNoMatch(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", indexSource, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	pkg, err := (&types.Config{Importer: importer.ForCompiler(fset, "source", nil)}).Check("p", fset, []*ast.File{f}, info)
	if err != nil {
		t.Fatal(err)
	}
	ins := inspector.New([]*ast.File{f})
	code := &syntax{info: info, inspector: ins, calls: newCallIndex(ins, info)}
	for _, tc := range []struct {
		rule string
		want int
	}{
		{"pattern: clock.Now()", 5},
		{"pattern: $f()\nwhere:\n  f: { object: { in: [time.Now] } }", 6},
		{"pattern: $f($*_)\nwhere:\n  f: { object: { in: [strings.TrimSpace, time.Now, strings.Contains, time.Now] } }", 8},
		{"pattern: $f($*_)\nwhere:\n  f: { object: { in: [p.conv, p.pair] } }", 3},
		{"pattern: $f($*_)\nwhere:\n  f: { object: { in: ['(sync.Mutex).Lock'] } }", 6},
		{"pattern: $f($*_)\nwhere:\n  f: { not: { object: { in: [time.Now] } } }", 22},
		{"pattern: $_.$m()\nwhere:\n  m: { object: { in: ['(sync.Mutex).Unlock'] } }", 6},
		{"pattern: $_[$_]($*_)", 1},
		{"pattern: $_()()", 1},
		{"pattern: \"[]byte($_)\"", 1},
		{"pattern: defer $_.Unlock()", 1},
		{"pattern: go $_.Lock()", 1},
		{"pattern: $x := clock.Now()", 2},
		{"pattern: $x, $y := clock.Now(), $_", 1},
		{"pattern: \"$x.Lock()\\n$*_\\n$x.Unlock()\"", 3},
		{"pattern: \"$x.Lock()\\n$*_\\ndefer $x.Unlock()\"", 1},
		{"pattern: \"$x.Lock()\\n$x.Lock()\"", 0},
		{"pattern: \"$t := clock.Now()\\n$*_\\nNow()\"", 1},
		{"pattern: \"$*_\\n$f()\\n$*_\"\nwhere:\n  f: { object: { in: ['(sync.Mutex).Unlock'] } }", 4},
	} {
		r := rule(t, "message: m\nhint: h\n"+tc.rule+"\n")
		opts, err := r.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		find := func(run func(pass *analysis.Pass)) []string {
			var out []string
			run(&analysis.Pass{Fset: fset, Pkg: pkg, Report: func(d analysis.Diagnostic) {
				out = append(out, fmt.Sprint(fset.Position(d.Pos), fset.Position(d.End)))
			}})
			return out
		}
		got := find(func(pass *analysis.Pass) { r.runAt(r.env(pass, code, opts), r.starts(ins, code.calls, opts)) })
		all := find(func(pass *analysis.Pass) { r.runAt(r.env(pass, code, opts), r.allStarts(ins)) })
		if !slices.Equal(got, all) || len(got) != tc.want {
			t.Errorf("%s\nthrough the index %q\nwithout it        %q\nwant %d", tc.rule, got, all, tc.want)
		}
	}
}
