package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
	"golang.org/x/tools/go/analysis/passes/modernize"
)

// modernizeCases are code for which a rule proposes something that does the same,
// with a want comment, and code for which it would not.
var modernizeCases = []struct {
	name     string
	analyzer *analysis.Analyzer
	src      string
}{
	{"embedlit", modernize.EmbedLitAnalyzer, `package a

type server struct{ Host, URL string }

type config struct{ server }

var cfg config

func url() string { return "http://" + cfg.Host }

func seenByCall() {
	cfg = config{}
	cfg.Host = "localhost"
	cfg.URL = url()
}

func captured() config {
	var c config
	host := func() string { return c.Host }
	c = config{}
	c.Host = "localhost"
	c.URL = host()
	return c
}

func withoutCall(host string) {
	cfg = config{} // want "embedded field assignment"
	cfg.Host = host
	cfg.URL = string([]byte(host))
}

func declared() config {
	c := config{} // want "embedded field assignment"
	c.Host = "localhost"
	c.URL = url()
	return c
}
`},
	{"errorsastype", modernize.ErrorsAsTypeAnalyzer, `package a

import (
	"errors"
	"os"
)

func lastOne(errs []error) string {
	var last *os.PathError
	for _, err := range errs {
		if errors.As(err, &last) {
			println("one")
		} else if last != nil {
			return last.Path
		}
	}
	return ""
}

func lastOneNegated(errs []error) {
	var last *os.PathError
	for _, err := range errs {
		if !errors.As(err, &last) {
			println(last)
		}
	}
}

func found(errs []error) string {
	var last *os.PathError
	for _, err := range errs {
		if errors.As(err, &last) { // want "errors.As can be simplified"
			return last.Path
		}
	}
	return ""
}

func eachRound(errs []error) {
	for _, err := range errs {
		var last *os.PathError
		if errors.As(err, &last) { // want "errors.As can be simplified"
			println(last.Path)
		} else {
			println(last)
		}
	}
}
`},
	{"forvar", modernize.ForVarAnalyzer, `package a

func clean(s string) (string, error) { return s, nil }

func closure(names []string) {
	for _, name := range names {
		name := name
		defer func() { println(name) }()
		name, err := clean(name)
		println(name, err)
	}
}

func assigned(names []string) {
	for _, name := range names {
		name := name // want "copying variable is unneeded"
		defer func() { println(name) }()
		name, _ = clean(name)
	}
}

func closureAfter(names []string) {
	for _, name := range names {
		name := name // want "copying variable is unneeded"
		name, err := clean(name)
		defer func() { println(name, err) }()
	}
}
`},
	{"mapsloop", modernize.MapsLoopAnalyzer, `package a

import "iter"

var current map[string]int

func entries() map[string]int { return current }

func load() map[string]int {
	current = map[string]int{}
	return map[string]int{"a": 1}
}

func reloaded() {
	for k, v := range load() {
		entries()[k] = v
	}
}

func collected(all iter.Seq2[string, int]) {
	for k, v := range all {
		entries()[k] = v
	}
}

func inOrder(from map[string]int) {
	for k, v := range from {
		entries()[k] = v // want "Replace m"
	}
	to := entries()
	for k, v := range load() {
		to[k] = v // want "Replace m"
	}
}
`},
	{"newexpr", modernize.NewExprAnalyzer, `package a

type pool struct{ used int }

func (p *pool) next() *pool { p.used++; return p }

func (p *pool) pointer(v int) *int { return &v } // want pointer:"newlike" "can be an inlinable wrapper"

func called(p *pool) *int { return p.next().pointer(7) }

func named(p *pool) *int { return p.pointer(7) } // want "can be simplified to new"
`},
	{"minmax", modernize.MinMaxAnalyzer, `package a

func ringDistance(a, b, n int) int {
	d := (a - b + n) % n
	if d > n-d {
		d = n - d
	}
	return d
}

type span struct{ from, to int }

func field(s span) span {
	s.to = 3
	if s.to < s.to+s.from {
		s.to = s.to + s.from
	}
	return s
}

func other(a, n int) int {
	d := a * 2
	if d > n-a { // want "can be modernized using min"
		d = n - a
	}
	return d
}

func both(a, b int) (d int) {
	if a > b {
		d = a
	} else {
		d = b
	}
	return d
}

func max(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

var size any = max(8, 12)
`},
	{"minmaxint", modernize.MinMaxAnalyzer, `package a

const header = 8

func max(a, b int) int { // want "user-defined max"
	if a > b {
		return a
	}
	return b
}

var size any = max(header, 12)
`},
	{"rangeint", modernize.RangeIntAnalyzer, `package a

func nextRound(rows [][]int) (full int) {
	col := 0
	for i, r := range rows {
		if i > 0 && col == len(rows[i-1]) {
			full++
		}
		for col = 0; col < len(r); col++ {
			if r[col] < 0 {
				break
			}
		}
	}
	return full
}

func ownRound(rows [][]int) {
	for _, r := range rows {
		var col int
		for col = 0; col < len(r); col++ { // want "range over int"
			println(r[col])
		}
	}
}

func unread(rows [][]int) {
	var col int
	for _, r := range rows {
		for col = 0; col < len(r); col++ { // want "range over int"
			println(r[col])
		}
	}
}
`},
	{"stditerators", modernize.StdIteratorsAnalyzer, `package a

import "reflect"

func changed(v reflect.Value) {
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
		}
		println(f.Kind(), v.Field(i).Kind())
	}
}

func changedOnly(v reflect.Value) {
	for i := 0; i < v.NumField(); i++ { // want "can simplified"
		f := v.Field(i)
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
		}
		println(f.Kind())
	}
}

func unchanged(v reflect.Value) {
	for i := range v.NumField() { // want "can simplified"
		f := v.Field(i)
		println(f.Kind(), v.Field(i).Kind())
	}
}
`},
	{"stringscutprefix", modernize.StringsCutPrefixAnalyzer, `package a

import "strings"

func all(s string) string {
	if strings.HasPrefix(s, "/") {
		for strings.HasPrefix(s, "/") {
			s = strings.TrimPrefix(s, "/")
		}
	}
	return s
}

func before(s string) {
	if strings.HasPrefix(s, "/") {
		if s = s[1:]; len(s) > 1 {
			println(strings.TrimPrefix(s, "/"))
		}
	}
}

func maybeEmpty(s, base string) string {
	if rest := strings.TrimPrefix(s, base); rest != s {
		return rest
	}
	return ""
}

func once(s string) string {
	if strings.HasPrefix(s, "/") { // want "can be simplified to CutPrefix"
		s = strings.TrimPrefix(s, "/")
	}
	return s
}

func after(s, base string) string {
	if strings.HasPrefix(s, base) { // want "can be simplified to CutPrefix"
		if rest := strings.TrimPrefix(s, base); rest != "" {
			s = rest
		}
	}
	return s
}

func inLoop(s string, ns []int) {
	if strings.HasPrefix(s, "/") { // want "can be simplified to CutPrefix"
		for range ns {
			println(strings.TrimPrefix(s, "/"))
		}
	}
}

func known(s string) string {
	if rest := strings.TrimPrefix(s, "/"); rest != s { // want "can be simplified to CutPrefix"
		return rest
	}
	return ""
}
`},
}

func TestModernizeKeepsMeaning(t *testing.T) {
	for _, c := range modernizeCases {
		t.Run(c.name, func(t *testing.T) {
			root, clean, err := analysistest.WriteFiles(map[string]string{"a/a.go": c.src})
			if err != nil {
				t.Fatal(err)
			}
			defer clean()
			analysistest.Run(t, root, c.analyzer, "a")
		})
	}
}

// The variable ok of the fix would be the result of the function in header, which the
// return without values returns, and is in the closure of deferred.
func TestStringsCutKeepsResult(t *testing.T) {
	root, clean, err := analysistest.WriteFiles(map[string]string{"a/a.go": `package a

import "strings"

func header(line string) (name string, ok bool) {
	i := strings.Index(line, ":") // want "can be simplified using strings.Cut"
	if i < 0 {
		return
	}
	name = strings.TrimSpace(line[:i])
	if name == "" {
		return
	}
	return name, true
}

func deferred(line string) string {
	_, ok := known[line]
	defer func() { println(ok) }()
	i := strings.Index(line, ":") // want "can be simplified using strings.Cut"
	if i < 0 {
		return ""
	}
	return line[:i]
}

var known map[string]bool

func plain(line string) (string, bool) {
	i := strings.Index(line, ":") // want "can be simplified using strings.Cut"
	if i < 0 {
		return "", false
	}
	return line[:i], true
}
`})
	if err != nil {
		t.Fatal(err)
	}
	defer clean()
	var fixable []int
	for _, res := range analysistest.Run(t, root, modernize.StringsCutAnalyzer, "a") {
		for _, d := range res.Diagnostics {
			if len(d.SuggestedFixes) > 0 {
				fixable = append(fixable, res.Pass.Fset.Position(d.Pos).Line)
			}
		}
	}
	if len(fixable) != 1 || fixable[0] != 30 {
		t.Errorf("there are fixes for lines %v, want 30", fixable)
	}
}
