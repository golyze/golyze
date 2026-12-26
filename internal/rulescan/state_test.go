package rulescan

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

// states maps a package of rules to its source. A comment "// state 0 2" stands on a
// line where the rules 0 and 2 of Analyzers write to what packages share, and
// "// group 0 2" says that these rules share it.
var states = map[string]string{
	"variables": `
var (
	counts  = map[string]int{}
	last    string
	total   int
	options struct{ names []string }
	table   [4]int
	nested  = &struct{ by map[string][]string }{by: map[string][]string{}}
)

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}}

func run(pass *analysis.Pass) (any, error) {
	counts[pass.Pkg.Path()] = 1 // state 0
	last = pass.Pkg.Path() // state 0
	total++ // state 0
	options.names = append(options.names, "x") // state 0
	table[1] = 2 // state 0
	nested.by["x"] = nil // state 0
	delete(counts, "x") // state 0
	clear(counts) // state 0
	copy(table[:], []int{1}) // state 0
	for i := range table {
		func() { table[i] = i }() // state 0
	}
	defer func() { last = "" }() // state 0
	return nil, nil
}
`,
	"values": `
type store struct {
	byName map[string]int
	next   *store
}

func (s *store) put(name string) { s.byName[name]++ } // state 0

func (s *store) inner() *store { return s.next }

var (
	kept  = &store{byName: map[string]int{}, next: &store{byName: map[string]int{}}}
	names = map[string]bool{}
	list  = []*store{kept}
)

type checker struct {
	pass  *analysis.Pass
	kept  *store
	local map[string]int
}

func (c *checker) check(n ast.Node) bool {
	c.local["x"]++
	c.kept.byName["y"]++ // state 0
	return true
}

func add(m map[string]bool, name string) {
	m[name] = true // state 0
}

func set[M ~map[string]V, V any](m M, name string, v V) {
	m[name] = v // state 0
}

func both() (int, map[string]bool) { return 0, names }

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}}

func run(pass *analysis.Pass) (any, error) {
	kept.put("x")
	kept.inner().byName["x"] = 1 // state 0
	add(names, "x")
	set(names, "x", true)
	_, m := both()
	m["x"] = true // state 0
	for _, s := range list {
		s.next = nil // state 0
	}
	c := &checker{pass: pass, kept: kept, local: map[string]int{}}
	for _, f := range pass.Files {
		ast.Inspect(f, c.check)
	}
	return nil, nil
}
`,
	"made": `
type rule struct {
	pass *analysis.Pass
	seen map[string]bool
}

func (r *rule) run(pass *analysis.Pass) (any, error) {
	r.pass = pass // state 0
	r.seen["x"] = true // state 0
	return nil, nil
}

func New() *analysis.Analyzer {
	r := &rule{seen: map[string]bool{}}
	return &analysis.Analyzer{Name: "x", Run: r.run}
}

func Counting(limit int) *analysis.Analyzer {
	n := 0
	return &analysis.Analyzer{Name: "y", Run: func(pass *analysis.Pass) (any, error) {
		n++ // state 1
		if n > limit {
			own := &rule{seen: map[string]bool{}}
			own.seen["x"] = true
		}
		return nil, nil
	}}
}

func Plain(limit int) *analysis.Analyzer {
	return &analysis.Analyzer{Name: "z", Run: func(pass *analysis.Pass) (any, error) {
		r := &rule{pass: pass, seen: map[string]bool{}}
		r.seen["x"] = limit > 0
		return nil, nil
	}}
}

var Analyzers = []*analysis.Analyzer{New(), Counting(1), Plain(2)}
`,
	"interfaces": `
type visitor struct{ found map[string]int }

func (v visitor) Visit(n ast.Node) ast.Visitor {
	v.found["x"]++ // state 0
	return v
}

type checking interface{ check(pass *analysis.Pass) }

type one struct{ n int }

func (o *one) check(pass *analysis.Pass) { o.n++ } // state 0

type two struct{ n int }

func (t two) check(pass *analysis.Pass) { t.n++ }

var found = map[string]int{}

var checks = []checking{&one{}, two{}}

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}}

func run(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		ast.Walk(visitor{found}, f)
	}
	for _, c := range checks {
		c.check(pass)
	}
	return nil, nil
}
`,
	"library": `
var (
	cache   typeutil.Map
	config  struct{ Names []string }
	sorted  []string
	pending = list.New()
	guarded sync.Map
	text    strings.Builder
)

type entry struct{ n int }

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}}

func run(pass *analysis.Pass) (any, error) {
	cache.Set(types.Typ[types.Int], 1) // state 0
	_ = json.Unmarshal(nil, &config) // state 0
	slices.Sort(sorted) // state 0
	pending.PushBack(1) // state 0
	text.WriteString("x") // state 0
	e, _ := guarded.LoadOrStore("x", &entry{})
	e.(*entry).n++ // state 0
	_ = slices.Contains(sorted, "x")
	return nil, nil
}
`,
	"mutex": `
var (
	mu      sync.Mutex
	rw      sync.RWMutex
	guarded = map[string][]string{}
	peeked  = map[string]bool{}
	left    int
	shut    int
	open    int
	own     int
	branch  int
	mixed   int
)

type config struct {
	sync.Mutex
	rules []string
}

func (c *config) compile() {
	c.Lock()
	defer c.Unlock()
	c.rules = append(c.rules, "x")
}

func (c *config) all() []string {
	c.Lock()
	rules := c.rules
	c.Unlock()
	return rules
}

var settings = &config{}

var Analyzers = []*analysis.Analyzer{{Name: "x", Run: run}, {Name: "y", Run: other}}

func get(name string) []string {
	rw.RLock()
	defer rw.RUnlock()
	return guarded[name]
}

func run(pass *analysis.Pass) (any, error) {
	rw.Lock()
	guarded["x"] = []string{"x"}
	peeked["x"] = true // state 0
	rw.Unlock()
	for _, name := range get("x") {
		_ = peeked[name]
	}
	mu.Lock()
	left++
	shut++ // state 0 1
	mu.Unlock()
	open++ // state 0
	rw.RLock()
	own++ // state 0
	rw.RUnlock()
	mu.Lock()
	if left > 1 {
		mu.Unlock()
	}
	branch++ // state 0
	mu.Lock()
	mixed++ // state 0
	mu.Unlock()
	rw.Lock()
	mixed++ // state 0
	rw.Unlock()
	var here sync.Mutex
	here.Lock()
	open++ // state 0
	here.Unlock()
	settings.compile()
	for range settings.all() {
	}
	return nil, nil
}

// group 0 1
func other(pass *analysis.Pass) (any, error) {
	mu.Lock()
	defer mu.Unlock()
	return left, func() error { return errors.New(strings.Repeat("x", shut)) }()
}
`,
	"none": `
var (
	once    sync.Once
	words   map[string]bool
	limit   int
	hits    atomic.Int64
	total   int64
	known   sync.Map
	buffers = sync.Pool{New: func() any { return new(bytes.Buffer) }}
	pattern = regexp.MustCompile("x")
	parsed  = sync.OnceValue(func() map[string]int { m := map[string]int{}; m["x"] = 1; return m })
	base    = config{names: map[string]bool{"x": true}, sizes: []int{1}}
)

type config struct {
	names map[string]bool
	sizes []int
}

type state struct {
	config
	pass *analysis.Pass
	seen map[string]bool
	all  []string
}

var Analyzer = &analysis.Analyzer{Name: "x", Doc: "x", Run: run}

var Analyzers = []*analysis.Analyzer{Analyzer}

func init() {
	Analyzer.Flags.IntVar(&limit, "limit", 1, "")
	base.names["y"] = true
	fill(base.names)
}

func fill(m map[string]bool) { m["z"] = true }

func load() { words = map[string]bool{} }

func run(pass *analysis.Pass) (any, error) {
	once.Do(load)
	once.Do(func() { words = map[string]bool{"x": true} })
	hits.Add(1)
	atomic.AddInt64(&total, 1)
	known.Store("x", 1)
	buf := buffers.Get().(*bytes.Buffer)
	buf.WriteString("x")
	buffers.Put(buf)
	s := &state{config: base, pass: pass, seen: map[string]bool{}}
	s.seen["x"] = base.names["x"] && words["x"] && parsed()["x"] > limit && pattern.MatchString("x")
	s.all = append(s.all, "x")
	fill(s.seen)
	sizes := append([]int(nil), base.sizes...)
	sizes[0] = 2
	c := base
	c.sizes = nil
	n := 0
	count := func() { n++ }
	for _, f := range pass.Files {
		ast.Inspect(f, func(ast.Node) bool { count(); s.all = nil; return true })
	}
	for i := range func(yield func(int) bool) { yield(1) } {
		func() { n += i }()
	}
	return nil, nil
}
`,
	"together": `
var (
	shared = map[string]int{}
	other  = map[string]int{}
	table  = map[string]int{"x": 1}
)

var helper = &analysis.Analyzer{Name: "helper", Run: func(*analysis.Pass) (any, error) {
	other["x"]++ // state 3 4
	return nil, nil
}}

func read(*analysis.Pass) (any, error) { return shared["x"] + table["x"], nil }

// group 0 1
// group 3 4
var Analyzers = []*analysis.Analyzer{
	{Name: "writes", Run: func(*analysis.Pass) (any, error) {
		shared["x"] = table["x"] // state 0 1
		return nil, nil
	}},
	{Name: "reads", Run: read},
	{Name: "apart", Run: func(*analysis.Pass) (any, error) { return table["x"], nil }},
	{Name: "requires", Requires: []*analysis.Analyzer{helper}, Run: func(*analysis.Pass) (any, error) { return nil, nil }},
	helper,
}
`,
	"unlisted": `
var n int

func count(*analysis.Pass) (any, error) {
	n++ // state -1
	return nil, nil
}

func all() []*analysis.Analyzer { return []*analysis.Analyzer{{Name: "x", Run: count}, {Name: "y"}} }

var Analyzers = all()
`,
	"assigned": `
var n int

var made = &analysis.Analyzer{Name: "x"}

func init() {
	made.Run = func(*analysis.Pass) (any, error) {
		n++ // state 0
		return nil, nil
	}
}

var Analyzers = []*analysis.Analyzer{made, {Name: "y"}}
`,
}

var stateImports = []string{
	"bytes", "container/list", "encoding/json", "errors", "go/ast", "go/types", "regexp", "slices", "strings", "sync", "sync/atomic",
	"golang.org/x/tools/go/analysis", "golang.org/x/tools/go/types/typeutil",
}

var stateMark = regexp.MustCompile(`// (state|group)((?: -?\d+)+)$`)

// TestStateful compares the writes that the scan finds with the marks in states.
func TestStateful(t *testing.T) {
	dir := module(t)
	for name, src := range states {
		file := filepath.Join(dir, name, "rule.go")
		var imports strings.Builder
		for _, path := range stateImports {
			if strings.Contains(src, filepath.Base(path)+".") {
				fmt.Fprintf(&imports, "\t%q\n", path)
			}
		}
		src = "package rule\n\nimport (\n" + imports.String() + ")\n" + src
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var want, groups []string
			for i, line := range strings.Split(src, "\n") {
				m := stateMark.FindStringSubmatch(line)
				if m == nil {
					continue
				}
				if m[1] == "group" {
					groups = append(groups, strings.TrimSpace(m[2]))
					continue
				}
				for rule := range strings.FieldsSeq(m[2]) {
					want = append(want, fmt.Sprintf("rule %s, line %d", rule, i+1))
				}
			}
			res, err := Scan(load.Options{Dir: dir, Patterns: []string{"./" + name}, Env: append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			byGroup := map[int][]string{}
			for _, s := range res.Stateful {
				if s.Module != "example.com/rules/"+name {
					t.Errorf("module %s", s.Module)
				}
				byGroup[s.Group] = append(byGroup[s.Group], strconv.Itoa(s.Rule))
				for _, w := range s.Writes {
					line, _, _ := strings.Cut(strings.TrimPrefix(w, filepath.Join(realDir(t, dir), name, "rule.go")+":"), ":")
					got = append(got, fmt.Sprintf("rule %d, line %s", s.Rule, line))
				}
			}
			slices.Sort(want)
			slices.Sort(got)
			if got = slices.Compact(got); !slices.Equal(got, want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			var gotGroups []string
			for _, rules := range byGroup {
				if len(rules) > 1 {
					gotGroups = append(gotGroups, strings.Join(rules, " "))
				}
			}
			slices.Sort(gotGroups)
			if !slices.Equal(gotGroups, groups) {
				t.Errorf("groups %q, want %q", gotGroups, groups)
			}
		})
	}
}

func realDir(t *testing.T, dir string) string {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return real
}
