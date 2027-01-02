package cli

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// behaviorCase is a package of a program, with a function Run whose result the fixes
// have to keep.
type behaviorCase struct {
	// rules are the rules whose findings Run has, by name after modernize/.
	rules string
	// fixed is whether a fix changes the code.
	fixed bool
	code  string
}

var behaviorCases = map[string]behaviorCase{
	"limit_of_the_variable": {"minmax", false, `
func dist(a, b, n int) (d int) {
	d = (a - b + n) % n
	if d > n-d {
		d = n - d
	}
	return d
}

func Run() any { return dist(0, 1, 10) }`},
	"limit_of_a_field": {"minmax", false, `
type window struct{ width, total int }

func Run() any {
	w := &window{total: 10}
	w.width = 8
	if w.width > w.total-w.width {
		w.width = w.total - w.width
	}
	return w.width
}`},
	"limit_of_the_same_name": {"minmax", true, `
func Run() any {
	opts := struct{ limit int }{5}
	limit := 1
	if opts.limit > limit {
		limit = opts.limit
	}
	return limit
}`},
	"value_of_the_variable": {"minmax", false, `
func Run() any {
	next, i := []int{1, 9}, 0
	i = next[i]
	if next[i] > 5 {
		i = 5
	}
	return i
}`},
	"limit": {"minmax", true, `
type window struct{ width, total int }

func (w *window) measure() int {
	w.total = 3
	return 8
}

func Run() any {
	w := &window{total: 10}
	w.width = w.measure()
	if w.width > w.total {
		w.width = w.total
	}
	n := w.width * 4
	if n < w.total {
		n = w.total
	}
	w.total = n - 20
	if w.total < 0 {
		w.total = 0
	}
	return []int{w.width, w.total, n}
}`},

	"cut_into_a_result": {"stringscut", false, `
func header(line string) (name string, ok bool) {
	i := strings.IndexByte(line, ':')
	if i < 0 {
		return
	}
	name = strings.TrimSpace(line[:i])
	if name == "" {
		return
	}
	return name, true
}

func Run() any {
	name, ok := header(": x")
	return []any{name, ok}
}`},
	"cut_into_a_deferred_variable": {"stringscut", false, `
func Run() (out any) {
	ok := false
	defer func() { out = ok }()
	line := "a: x"
	i := strings.Index(line, ":")
	if i < 0 {
		return nil
	}
	return line[:i]
}`},
	"cut_below_another_ok": {"stringscut", false, `
func Run() any {
	line, known := "a", map[string]bool{"a": true}
	i := strings.Index(line, ":")
	if v, ok := known[line]; ok {
		if i >= 0 {
			return line[:i]
		}
		return v
	}
	return i >= 0
}`},
	"cut": {"stringscut", true, `
func header(line string, known map[string]bool) (name string, ok bool) {
	i := strings.Index(line, ":")
	if i < 0 {
		return "", false
	}
	return line[:i], known[line[i+1:]]
}

func after(line string) string {
	n, ok := map[string]int{"a": 1}[line]
	if !ok {
		n = 2
	}
	i := strings.Index(line, ":")
	if i < 0 {
		return strings.Repeat("-", n)
	}
	return line[i+1:]
}

func Run() any {
	name, ok := header("a:b", map[string]bool{"b": true})
	return []any{name, ok, after("a"), after("a:b")}
}`},

	"prefix_in_a_loop": {"stringscutprefix", false, `
func Run() any {
	s := "//a"
	if strings.HasPrefix(s, "/") {
		for strings.HasPrefix(s, "/") {
			s = strings.TrimPrefix(s, "/")
		}
	}
	return s
}`},
	"prefix_of_a_changed_string": {"stringscutprefix", false, `
func Run() any {
	s := "/A"
	if strings.HasPrefix(s, "/") {
		if s = strings.ToLower(s); s != "" {
			return strings.TrimPrefix(s, "/")
		}
	}
	return s
}`},
	"prefix_in_a_closure": {"stringscutprefix", true, `
func Run() any {
	s, rest := "/a", func() string { return "" }
	if strings.HasPrefix(s, "/") {
		rest = func() string { return strings.TrimPrefix(s, "/") }
	}
	for _, name := range []string{"b"} {
		s := name
		_ = s
	}
	return rest()
}

func other(s string) string {
	s = "/" + s
	return s
}`},
	"prefix_of_a_changed_field": {"stringscutprefix", false, `
type reader struct{ line string }

func (r *reader) next() string {
	r.line = "/b"
	return "-"
}

func Run() any {
	r := &reader{"/a"}
	if strings.HasPrefix(r.line, "/") {
		return r.next() + strings.TrimPrefix(r.line, "/")
	}
	return nil
}`},
	"prefix_later": {"stringscutprefix", false, `
func Run() any {
	s, rest := "/a", func() string { return "" }
	if strings.HasPrefix(s, "/") {
		rest = func() string { return strings.TrimPrefix(s, "/") }
	}
	s = "/b"
	return rest()
}`},
	"prefix_of_another_variable": {"stringscutprefix", false, `
func Run() any {
	s := "/a"
	if strings.HasPrefix(s, "/") {
		for _, s := range []string{"/b"} {
			_ = s
			return strings.TrimPrefix(s, "/")
		}
	}
	return s
}`},
	"prefix_that_is_empty": {"stringscutprefix", false, `
func route(path, base string) string {
	if rest := strings.TrimPrefix(path, base); rest != path {
		return "under the base: " + rest
	}
	return "elsewhere: " + path
}

func Run() any { return route("/a", "") }`},
	"prefix": {"stringscutprefix", true, `
type reader struct{ line string }

func Run() any {
	s, r := "/a", &reader{"b/"}
	if strings.HasPrefix(s, "/") {
		s = strings.TrimPrefix(s, "/")
	}
	if strings.HasSuffix(r.line, "/") {
		r.line = strings.ToUpper(strings.TrimSuffix(r.line, "/"))
	}
	if strings.HasPrefix(s, "a") {
		for range 2 {
			r.line += strings.TrimPrefix(s, "a") + "!"
		}
	}
	if rest := strings.TrimPrefix(r.line, s+"/"); rest != r.line {
		s = rest
	}
	return []string{s, r.line}
}`},

	"copy_to_a_call": {"mapsloop", false, `
type registry struct{ current map[string]int }

func (r *registry) load() map[string]int {
	r.current = map[string]int{"loaded": 1}
	return map[string]int{"extra": 2}
}

func (r *registry) entries() map[string]int { return r.current }

func Run() any {
	r := &registry{current: map[string]int{}}
	for k, v := range r.load() {
		r.entries()[k] = v
	}
	return r.current
}`},
	"collect_from_itself": {"mapsloop", false, `
type set struct{ m map[int]int }

func (s *set) all() iter.Seq2[int, int] {
	return func(yield func(int, int) bool) {
		if !yield(len(s.m), 0) {
			return
		}
	}
}

func Run() any {
	s := &set{map[int]int{1: 1, 2: 2}}
	all := s.all()
	s.m = map[int]int{}
	for k, v := range all {
		s.m[k] = v
	}
	return s.m
}`},
	"copy": {"mapsloop", true, `
type registry struct{ current map[string]int }

func (r *registry) load() map[string]int {
	r.current = map[string]int{"loaded": 1}
	return map[string]int{"extra": 2}
}

func (r *registry) entries() map[string]int { return r.current }

func Run() any {
	r, more := &registry{current: map[string]int{}}, map[string]int{"more": 3}
	for k, v := range r.load() {
		r.current[k] = v
	}
	for k, v := range more {
		r.entries()[k] = v
	}
	m := map[int]string{}
	for k, v := range slices.All([]string{"a"}) {
		m[k] = v
	}
	return []any{r.current, m}
}`},

	"element_taken_again": {"stditerators", false, `
func Run() any {
	v := reflect.ValueOf(struct{ Port *int }{new(int)})
	var out []string
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
		}
		out = append(out, f.Kind().String(), v.Field(i).Kind().String())
	}
	return out
}`},
	"elements_of_a_changed_value": {"stditerators", false, `
func Run() any {
	t := reflect.TypeFor[struct{ A struct{ B, C int } }]()
	var out []string
	for i := 0; i < t.NumField(); i++ {
		out = append(out, t.Field(i).Name)
		if t.NumField() == 1 {
			t = reflect.TypeFor[struct{ B, C int }]()
		}
	}
	return out
}`},
	"elements_of_another_variable": {"stditerators", false, `
func Run() any {
	t := reflect.TypeFor[struct{ A, B int }]()
	var out []string
	for i := range t.NumField() {
		if t := reflect.TypeFor[struct{ C, D int }](); t != nil {
			out = append(out, t.Field(i).Name)
		}
	}
	return out
}`},
	"element_named_as_another_variable": {"stditerators", false, `
func Run() any {
	v := reflect.ValueOf(struct{ A, B int }{1, 2})
	f := reflect.ValueOf("all")
	var out []string
	for i := range v.NumField() {
		if f := v.Field(i); f.Int() == 1 {
			out = append(out, f.String())
		}
		out = append(out, f.String())
	}
	return append(out, f.String())
}`},
	"elements": {"stditerators", true, `
func Run() any {
	v := reflect.ValueOf(struct {
		Port *int
		Name string
	}{new(int), "a"})
	var out []string
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() == reflect.Pointer {
			f = f.Elem()
		}
		out = append(out, f.Kind().String())
	}
	for i := range v.Type().NumField() {
		out = append(out, v.Type().Field(i).Name, v.Type().Field(i).Type.String())
	}
	return out
}`},

	"function_of_constants": {"minmax", false, `
func max(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

func Run() any { return fmt.Sprintf("%T", max(8, 12)) }`},
	"function_of_values": {"minmax", true, `
func max(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

func Run() any {
	n := uint32(8)
	return fmt.Sprintf("%T", max(n, 12))
}`},

	"copy_assigned_again": {"forvar", false, `
func Run() any {
	var later []func() string
	for _, name := range []string{" a "} {
		name := name
		later = append(later, func() string { return name })
		name, err := strings.TrimSpace(name), error(nil)
		if err != nil || name == "" {
			return err
		}
	}
	return later[0]()
}`},
	"copy_assigned_through_a_pointer": {"forvar", false, `
type counter struct{ n int }

func (c *counter) get() int { return c.n }

func Run() any {
	var later []func() int
	for _, c := range []counter{{1}} {
		c := c
		later = append(later, c.get)
		p := &c
		c, ok := counter{2}, true
		later = append(later, func() int { return p.n + c.n }, func() int { return map[bool]int{true: 1}[ok] })
	}
	return []int{later[0](), later[1]()}
}`},
	"copy_of_another_type": {"forvar", false, `
type failure struct{}

func (*failure) Error() string { return "" }

func check() (*failure, bool) { return nil, true }

func Run() any {
	var out []any
	for _, err := range []error{nil} {
		err := err
		out = append(out, err == nil)
		err, ok := check()
		out = append(out, error(err) == nil, fmt.Sprintf("%T", any(&err)), ok)
	}
	return out
}`},
	"copies": {"forvar", true, `
func Run() any {
	var out []func() string
	for i, name := range []string{" a ", "b"} {
		i, name := i, name
		name, ok := strings.TrimSpace(name), i > 0
		out = append(out, func() string { return fmt.Sprint(i, name, ok) })
	}
	for _, name := range []string{"c"} {
		name := name
		name += "d"
		out = append(out, func() string { return name })
	}
	return []string{out[0](), out[1](), out[2]()}
}`},

	"literal_read_by_a_call": {"embedlit", false, `
type server struct {
	Host, URL string
}

type config struct{ server }

var cfg config

func url() string { return "http://" + cfg.Host }

func Run() any {
	cfg = config{}
	cfg.Host = "localhost"
	cfg.URL = url()
	return cfg.URL
}`},
	"literal_read_by_a_pointer": {"embedlit", false, `
type server struct {
	Host, URL string
}

type config struct{ server }

func Run() any {
	cfg := config{server{Host: "old"}}
	p := &cfg
	cfg = config{}
	cfg.Host = "new"
	cfg.URL = p.Host
	return cfg
}`},
	"literals": {"embedlit", true, `
type server struct {
	Host, URL string
}

type config struct{ server }

var global config

func host() string { return "localhost" + global.URL }

func Run() any {
	cfg := config{}
	cfg.Host = host()
	global = config{}
	global.Host = "a"
	global.URL = cfg.Host
	var c config
	c = config{}
	c.Host = host()
	return []config{cfg, global, c}
}`},

	"index_of_the_last_round": {"rangeint", false, `
func Run() any {
	rows := [][]int{{1, 2}, {3}}
	full, col := 0, 0
	for i, r := range rows {
		if i > 0 && col == len(rows[i-1]) {
			full++ // the row before had no negative number
		}
		for col = 0; col < len(r); col++ {
			if r[col] < 0 {
				break
			}
		}
	}
	return full
}`},
	"index": {"rangeint", true, `
func Run() any {
	sum, i := 0, 5
	sum += i
	for i = 0; i < 3; i++ {
		sum += i
	}
	for range 2 {
		var j int
		sum += j
		for j = 0; j < 3; j++ {
			sum += j
		}
	}
	return sum
}`},

	"error_from_before": {"errorsastype", false, `
type failure struct{}

func (failure) Error() string { return "failure" }

func Run() any {
	var out []string
	var last failure
	var seen *failure
	for _, err := range []error{&failure{}, errors.New("x")} {
		if errors.As(err, &seen) {
			out = append(out, "failure")
		} else if seen != nil {
			out = append(out, "after one")
		}
	}
	return fmt.Sprint(out, last)
}`},
	"error_from_before_negated": {"errorsastype", false, `
type failure struct{}

func (failure) Error() string { return "failure" }

func Run() any {
	var out []bool
	var seen *failure
	for _, err := range []error{&failure{}, errors.New("x")} {
		if !errors.As(err, &seen) {
			out = append(out, seen != nil)
		}
	}
	return out
}`},
	"error_of_all_rounds": {"errorsastype", false, `
type failure struct{ n int }

func (*failure) Error() string { return "failure" }

func Run() any {
	var later []func() int
	var seen *failure
	for _, err := range []error{&failure{1}, &failure{2}} {
		if errors.As(err, &seen) {
			later = append(later, func() int { return seen.n })
		}
	}
	return []int{later[0](), later[1]()}
}`},
	"error": {"errorsastype", true, `
type failure struct{ n int }

func (*failure) Error() string { return "failure" }

func Run() any {
	var later []func() int
	for _, err := range []error{&failure{1}, errors.New("x")} {
		var seen *failure
		if errors.As(err, &seen) {
			later = append(later, func() int { return seen.n })
		} else {
			later = append(later, func() int { return map[bool]int{true: 5}[seen == nil] })
		}
	}
	var outside *failure
	for range 2 {
		if errors.As(&failure{3}, &outside) {
			later = append(later, map[int]func() int{3: later[0]}[outside.n])
		}
	}
	return []int{later[0](), later[1](), later[2]()}
}`},

	// The fix is of the method, which a comment marks as one to inline.
	"method_of_a_call": {"newexpr", true, `
type parser struct{ n int }

func (p *parser) next() *parser { p.n++; return p }

func (p *parser) boxed(v int) *int { return &v }

func Run() any {
	p := &parser{}
	return []int{*p.next().boxed(7), p.n}
}`},
	"method": {"newexpr", true, `
type parser struct{ n int }

func (p *parser) boxed(v int) *int { return &v }

func (p *parser) next() int { p.n++; return p.n }

func Run() any {
	p := &parser{}
	return []int{*p.boxed(p.next()), p.n}
}`},
}

// TestFixesKeepBehavior runs a program before and after its fixes. A fix of an
// analyzer from upstream can compile and change a result, so a new version of it is
// checked here too.
func TestFixesKeepBehavior(t *testing.T) {
	textFormat(t)
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	imports, calls, rules := "", "", map[string]bool{}
	names := slices.Sorted(maps.Keys(behaviorCases))
	for _, name := range names {
		c := behaviorCases[name]
		used := ""
		for _, path := range []string{"errors", "fmt", "iter", "reflect", "slices", "strings"} {
			if strings.Contains(c.code, path+".") {
				used += fmt.Sprintf("import %q\n", path)
			}
		}
		files[name+"/a.go"] = "package " + name + "\n\n" + used + c.code + "\n"
		imports += fmt.Sprintf("import %q\n", "example.com/m/"+name)
		calls += fmt.Sprintf("\tfmt.Printf(\"%%s: %%v\\n\", %q, %s.Run())\n", name, name)
		rules["modernize/"+c.rules] = true
	}
	files["main.go"] = "package main\n\nimport \"fmt\"\n" + imports + "\nfunc main() {\n" + calls + "}\n"
	files[".golyze.yaml"] = "rules:\n"
	for _, r := range slices.Sorted(maps.Keys(rules)) {
		files[".golyze.yaml"] += "  " + r + ": error\n"
	}
	module(t, files)

	before := outputByCase(t)
	_, stdout, stderr := run("run", "--fix")
	after := outputByCase(t)
	for _, name := range names {
		c := behaviorCases[name]
		if before[name] == "" || before[name] != after[name] {
			t.Errorf("%s: the program prints %q, and %q with the fixes", name, before[name], after[name])
		}
		code, err := os.ReadFile(name + "/a.go")
		if err != nil {
			t.Fatal(err)
		}
		if fixed := string(code) != files[name+"/a.go"]; fixed != c.fixed {
			t.Errorf("%s: fixed is %v, want %v", name, fixed, c.fixed)
		}
	}
	if t.Failed() {
		t.Logf("%s%s", stdout, stderr)
	}
}

// outputByCase runs the program in the current directory, and returns what it prints
// for each case.
func outputByCase(t *testing.T) map[string]string {
	t.Helper()
	// A fix can make a loop endless.
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "run", ".")
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		t.Errorf("go run: %v", err)
	}
	byCase := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, result, _ := strings.Cut(line, ": ")
		byCase[name] = result
	}
	return byCase
}
