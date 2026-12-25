package engine

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// withTypeRules adds rules to the files of a module: yes reports the arguments
// of sink that meet the condition, and no the others.
func withTypeRules(files map[string]string, condition string) map[string]string {
	out := maps.Clone(files)
	out["go.mod"] = "module example.com/m\n\ngo 1.27\n"
	out["golyze.yaml"] = "rules:\n  local/yes: error\n  local/no: error\n"
	out[".golyze/rules/yes.yaml"] = "message: '{x}'\nhint: h\npattern: sink($x)\nwhere: { x: { " + condition + " } }\n"
	out[".golyze/rules/no.yaml"] = "message: '{x}'\nhint: h\npattern: sink($x)\nwhere: { x: { not: { " + condition + " } } }\n"
	return out
}

// lintNamed lints the targets and returns the rule and text of each issue by
// file, and what the run warned of.
func lintNamed(t *testing.T, dir, cacheDir string, targets ...string) (string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var warned strings.Builder
	res, err := Run(Options{Dir: dir, Patterns: targets, Config: cfg, CacheDir: cacheDir, Warn: &warned})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, is := range res.Issues {
		rel, _ := filepath.Rel(dir, is.Pos.Filename)
		out = append(out, filepath.ToSlash(rel)+" "+strings.TrimPrefix(is.Rule, "local/")+" "+is.Text)
	}
	slices.Sort(out)
	return strings.Join(out, "\n"), warned.String()
}

// TestTypeOfPackageNotImported checks that a condition on a type holds in a
// package that does not import the one of the type as it does in one that does,
// whichever packages a run lints.
func TestTypeOfPackageNotImported(t *testing.T) {
	const values = `
type V struct{}

func (V) String() string { return "" }

type G struct{}

func (*G) Get(string) (int, error) { return 0, nil }

func sink(any) {}

func f(v V, g *G, n int, pt struct{ X int }) {
	sink(v)
	sink(g)
	sink(n)
	sink(pt)
}
`
	files := map[string]string{
		"plain/p.go":       "package plain\n" + values,
		"imports/p.go":     "package imports\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/m/gen\"\n\t\"example.com/m/ifaces\"\n)\n\nvar (\n\t_ fmt.Stringer\n\t_ gen.Store[int]\n\t_ ifaces.Handler\n)\n" + values,
		"gen/gen.go":       "package gen\n\ntype Store[T any] interface{ Get(string) (T, error) }\n\ntype Point struct{ X int }\n\ntype Num interface{ ~int | ~float64 }\n",
		"domain/d.go":      "package domain\n\nimport \"example.com/m/ids\"\n\ntype Event struct{}\n\nfunc (Event) Key() ids.ID { return 0 }\n\ntype H struct{}\n\nfunc (H) Handle(Event) {}\n\nfunc sink(any) {}\n\nfunc f(h H, fn func(Event)) {\n\tsink(h)\n\tsink(fn)\n}\n",
		"domain/d_test.go": "package domain\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { f(H{}, nil) }\n",
		"ids/ids.go":       "package ids\n\ntype ID int\n",
		"keyed/k.go":       "package keyed\n\nimport \"example.com/m/ids\"\n\ntype Keyed interface{ Key() ids.ID }\n\ntype Store[T Keyed] interface{ Handle(T) }\n\ntype Set[K ~string] interface{ Has(K) bool }\n",
		"ifaces/i.go":      "package ifaces\n\nimport \"example.com/m/domain\"\n\ntype Handler interface{ Handle(domain.Event) }\n\ntype Fn func(domain.Event)\n",
	}
	for condition, holds := range map[string]string{ // for one value of plain and imports, or of domain
		"implements: fmt.Stringer":                                            "v",
		"implements: 'interface{ fmt.Stringer }'":                             "v",
		"implements: 'example.com/m/gen.Store[int]'":                          "g",
		"implements: example.com/m/gen.Num":                                   "n",
		"assignable-to: example.com/m/gen.Point":                              "pt",
		"implements: example.com/m/ifaces.Handler":                            "h",
		"implements: 'interface{ Handle(example.com/m/domain.Event) }'":       "h",
		"assignable-to: example.com/m/ifaces.Fn":                              "fn",
		"implements: 'example.com/m/keyed.Store[example.com/m/domain.Event]'": "h",
	} {
		t.Run(condition, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, withTypeRules(files, condition))
			for _, targets := range [][]string{{"./plain", "./imports", "./domain"}, {"./plain"}, {"./domain"}} {
				var want []string
				for _, pkg := range targets {
					file, values := "plain/p.go", []string{"v", "g", "n", "pt"}
					switch pkg {
					case "./imports":
						file = "imports/p.go"
					case "./domain":
						file, values = "domain/d.go", []string{"h", "fn"}
					}
					for _, v := range values {
						rule := "no"
						if v == holds {
							rule = "yes"
						}
						want = append(want, file+" "+rule+" "+v)
					}
				}
				slices.Sort(want)
				got, warned := lintNamed(t, dir, t.TempDir(), targets...)
				if want := strings.Join(want, "\n"); got != want || warned != "" {
					t.Errorf("%q: got\n%s\nwant\n%s\nwarned %q", targets, got, want, warned)
				}
			}
		})
	}
}

// TestTypeNotFound checks that golyze says which type it cannot find, on each
// run, and that nothing is reported as if no value had it.
func TestTypeNotFound(t *testing.T) {
	const p = "package p\n\ntype V struct{}\n\nfunc (V) Same(V) {}\n\ntype ID int\n\ntype W struct{}\n\nfunc (W) Key() ID { return 0 }\n\nfunc (V) Take(W) {}\n\nvar Config V\n\nfunc sink(any) {}\n\nfunc f(v V) { sink(v) }\n"
	for _, tc := range []struct {
		name, condition, want string
		warn                  []string // each on the line of both rules
	}{
		{name: "no such package", condition: "implements: example.com/m/none.I", warn: []string{"example.com/m/none.I", "none"}},
		{name: "no such type", condition: "assignable-to: '*fmt.Strnger'", warn: []string{"fmt.Strnger", "package fmt has no type Strnger"}},
		{name: "no such type in the package", condition: "implements: Missing", warn: []string{"the type Missing", "no package of this run that the rule is on for declares it"}},
		{name: "packages of the same name", condition: "implements: store.I", warn: []string{"store.I", "example.com/m/a/store.I or example.com/m/b/store.I", "write the import path"}},
		{name: "a type that does not compile", condition: "implements: example.com/m/broken.I", warn: []string{"broken.I", "does not compile", "undefined: Undefined"}},
		{name: "a type argument that the constraint refuses", condition: "implements: 'example.com/m/set.Set[int]'", warn: []string{"example.com/m/set.Set[int]", "no valid type", "int does not satisfy ~string"}},
		{name: "a generic type without arguments", condition: "assignable-to: '[]example.com/m/set.Set'", warn: []string{"[]example.com/m/set.Set", "no valid type", "without instantiation"}},
		{name: "a type argument of the linted package", condition: "implements: 'example.com/m/set.Of[V]'", want: "p/p.go yes v"},
		{name: "a type argument that a package importing the linted one takes", condition: "implements: 'example.com/m/of.Keyed[W]'", want: "p/p.go yes v"},
		{name: "a type of a test file", condition: "implements: 'example.com/m/set.Of[InTest]'", want: "p/p.go no v"},
		{name: "a variable of the name", condition: "assignable-to: '*Config'", warn: []string{"the type Config", "declares it"}},
		{name: "a variable of the name alone", condition: "assignable-to: Config", warn: []string{"the type Config", "declares it"}},
		{name: "the only package of a name", condition: "implements: only.I", want: "p/p.go no v"},
		{name: "a package of a name that golyze did not read", condition: "implements: unread.I", warn: []string{"unread.I", "write the import path"}},
		{name: "a type that a package has under its path", condition: "implements: example.com/m/a/store.I", want: "p/p.go no v"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, cache := t.TempDir(), t.TempDir()
			writeTree(t, dir, withTypeRules(map[string]string{
				"p/p.go":           p,
				"a/store/s.go":     "package store\n\ntype I interface{ A() }\n",
				"b/store/s.go":     "package store\n\ntype I interface{ B() }\n",
				"a/only/o.go":      "package only\n\ntype I interface{ A() }\n",
				"unread/u.go":      "package unread\n\ntype I interface{ A() }\n",
				"p/p_test.go":      "package p\n\ntype InTest struct{}\n\nfunc (InTest) Same(InTest) {}\n",
				"of/of.go":         "package of\n\nimport \"example.com/m/p\"\n\ntype Keyed[T interface{ Key() p.ID }] interface{ Take(T) }\n",
				"set/s.go":         "package set\n\ntype Set[K ~string] interface{ Has(K) bool }\n\ntype Of[T interface{ Same(T) }] interface{ Same(T) }\n",
				"broken/broken.go": "package broken\n\ntype I interface{ M(Undefined) }\n",
			}, tc.condition))
			for _, run := range []string{"first", "second"} {
				got, warned := lintNamed(t, dir, cache, "./p", "./a/...", "./b/...")
				if got != tc.want {
					t.Errorf("%s run: got %q, want %q", run, got, tc.want)
				}
				lines := strings.Split(strings.TrimSuffix(warned, "\n"), "\n")
				if len(tc.warn) == 0 {
					if warned != "" {
						t.Errorf("%s run warned of %q", run, warned)
					}
					continue
				}
				if len(lines) != 2 {
					t.Fatalf("%s run: %d lines, want one for each rule:\n%s", run, len(lines), warned)
				}
				for i, rule := range []string{"local/no", "local/yes"} {
					for _, part := range append([]string{rule}, tc.warn...) {
						if !strings.Contains(lines[i], part) {
							t.Errorf("%s run: %q does not have %q", run, lines[i], part)
						}
					}
				}
			}
		})
	}
}

// TestTypeOfPackagesOfTheSameName checks which of two packages a rule means
// that gives the name instead of the import path: the one that the linted
// package reaches with the fewest imports.
func TestTypeOfPackagesOfTheSameName(t *testing.T) {
	dir := t.TempDir()
	use := func(pkg, path string) string {
		return "package " + pkg + "\n\nimport _ \"" + path + "\"\n\ntype A struct{}\n\nfunc (A) A() {}\n\ntype B struct{}\n\nfunc (B) B() {}\n\nfunc sink(any) {}\n\nfunc f(a A, b B) {\n\tsink(a)\n\tsink(b)\n}\n"
	}
	writeTree(t, dir, withTypeRules(map[string]string{
		"a/store/s.go": "package store\n\ntype I interface{ A() }\n",
		"b/store/s.go": "package store\n\nimport _ \"example.com/m/a/store\"\n\ntype I interface{ B() }\n",
		"via/v.go":     "package via\n\nimport _ \"example.com/m/a/store\"\n",
		"direct/d.go":  use("direct", "example.com/m/b/store"),
		"far/f.go":     use("far", "example.com/m/via"),
	}, "implements: store.I"))
	got, warned := lintNamed(t, dir, t.TempDir(), "./direct", "./far")
	if want := "direct/d.go no a\ndirect/d.go yes b\nfar/f.go no b\nfar/f.go yes a"; got != want || warned != "" {
		t.Errorf("got\n%s\nwant\n%s\nwarned %q", got, want, warned)
	}
}
