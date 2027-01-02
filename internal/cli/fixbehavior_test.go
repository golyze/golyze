package cli

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/engine"
)

// behaviorCase is a package of a program, with a function Run whose result the fixes
// have to keep.
type behaviorCase struct {
	// rules are the rules whose findings Run has, by name after modernize/.
	rules string
	// left is why golyze leaves out the fix, or "" when it makes it.
	left string
	code string
}

var behaviorCases = map[string]behaviorCase{
	"limit_of_the_variable": {"minmax", "the limit depends on the variable", `
func dist(a, b, n int) (d int) {
	d = (a - b + n) % n
	if d > n-d {
		d = n - d
	}
	return d
}

func Run() any { return dist(0, 1, 10) }`},
	"limit_of_a_field": {"minmax", "the limit depends on the variable", `
type window struct{ width, total int }

func Run() any {
	w := &window{total: 10}
	w.width = 8
	if w.width > w.total-w.width {
		w.width = w.total - w.width
	}
	return w.width
}`},
	"value_of_the_variable": {"minmax", "the limit depends on the variable", `
func Run() any {
	next, i := []int{1, 9}, 0
	i = next[i]
	if next[i] > 5 {
		i = 5
	}
	return i
}`},
	"limit": {"minmax", "", `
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

	"cut_into_a_result": {"stringscut", "it assigns to the variable ok", `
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
	"cut_into_a_deferred_variable": {"stringscut", "it assigns to the variable ok", `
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
	"cut_below_another_ok": {"stringscut", "it declares the name ok", `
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
	"cut": {"stringscut", "", `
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

	"prefix_in_a_loop": {"stringscutprefix", "the string can change", `
func Run() any {
	s := "//a"
	if strings.HasPrefix(s, "/") {
		for strings.HasPrefix(s, "/") {
			s = strings.TrimPrefix(s, "/")
		}
	}
	return s
}`},
	"prefix_of_a_changed_string": {"stringscutprefix", "the string can change", `
func Run() any {
	s := "/A"
	if strings.HasPrefix(s, "/") {
		if s = strings.ToLower(s); s != "" {
			return strings.TrimPrefix(s, "/")
		}
	}
	return s
}`},
	"prefix_of_a_changed_field": {"stringscutprefix", "the string can change", `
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
	"prefix_later": {"stringscutprefix", "the string can change", `
func Run() any {
	s, rest := "/a", func() string { return "" }
	if strings.HasPrefix(s, "/") {
		rest = func() string { return strings.TrimPrefix(s, "/") }
	}
	s = "/b"
	return rest()
}`},
	"prefix_of_another_variable": {"stringscutprefix", "different variables of the same name", `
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
	"prefix_that_is_empty": {"stringscutprefix", "for an empty string to cut off", `
func route(path, base string) string {
	if rest := strings.TrimPrefix(path, base); rest != path {
		return "under the base: " + rest
	}
	return "elsewhere: " + path
}

func Run() any { return route("/a", "") }`},
	"prefix": {"stringscutprefix", "", `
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

	"copy_to_a_call": {"mapsloop", "before the one for the source", `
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
	"collect_from_itself": {"mapsloop", "the iterator can read the map", `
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
	"copy": {"mapsloop", "", `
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

	"element_taken_again": {"stditerators", "takes the element again", `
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
	"elements_of_a_changed_value": {"stditerators", "the loop changes what it goes over", `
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
	"elements_of_another_variable": {"stditerators", "different variables of the same name", `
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
	"element_named_as_another_variable": {"stditerators", "which means something else there", `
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
	"elements": {"stditerators", "", `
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
}

// TestFixesKeepBehavior runs a program before and after its fixes. A fix of an
// analyzer from upstream can compile and change a result, so a new version of it is
// checked here too. A case whose fix is no longer wrong fails by what golyze says.
func TestFixesKeepBehavior(t *testing.T) {
	textFormat(t)
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	imports, calls, rules := "", "", map[string]bool{}
	names := slices.Sorted(maps.Keys(behaviorCases))
	for _, name := range names {
		c := behaviorCases[name]
		used := ""
		for _, path := range []string{"iter", "reflect", "slices", "strings"} {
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

	lookup, err := configs("")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine.Run(engine.Options{Dir: dir, Patterns: []string{"./..."}, Configs: lookup, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	made, left := map[string]int{}, map[string][]string{}
	for _, is := range res.Issues {
		name := filepath.Base(filepath.Dir(is.Pos.Filename))
		if f := is.OfferedFix(); f == nil || f.LeftOut == "" {
			made[name]++
		} else {
			left[name] = append(left[name], f.LeftOut)
		}
	}

	before := outputByCase(t)
	_, stdout, stderr := run("run", "--fix")
	after := outputByCase(t)
	for _, name := range names {
		c := behaviorCases[name]
		if before[name] == "" || before[name] != after[name] {
			t.Errorf("%s: the program prints %q, and %q with the fixes", name, before[name], after[name])
		}
		if c.left == "" && (made[name] == 0 || left[name] != nil) || c.left != "" && (made[name] > 0 || len(left[name]) != 1 || !strings.Contains(left[name][0], c.left)) {
			t.Errorf("%s: %d fixes and %q left out, want %q", name, made[name], left[name], c.left)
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
