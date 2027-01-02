package engine

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// TestMissingTypes lints packages that use what another package declares
// with types that do not exist. Each has an unused function, which is found
// exactly in those that need none of these types.
func TestMissingTypes(t *testing.T) {
	const (
		decls = `package b

type T struct {
	F  X
	OK int
}

func New() T            { return T{} }
func (T) Take(X) error  { return nil }
func (T) Close() error  { return nil }
func Two() (X, error)   { return X{}, nil }
func Each[A any](A) []X { return nil }

type (
	D     X
	Alias = X
	Arr   [N]int
	List  []X
	Tree  []Tree
	Box[A any] struct{ V A }
	Seq interface {
		~[]int
		Ints
	}
	Doer  interface {
		Do(X) error
		Close() error
	}
)

var V X
`
		notAnalyzed = "this package was not analyzed, because"
		missing     = "package b\n"
		declared    = "package b\n\ntype X struct{ Y int }\n\nconst N = 3\n\ntype Ints interface{ ~[]int }\n"
	)
	broken := map[string]string{
		"field":      "func F() { _ = b.New().F.Y }",
		"copied":     "func F() { x := b.New().F; _ = x }",
		"key":        "func F() b.T { return b.T{F: b.V, OK: 1} }",
		"unkeyed":    "func F() b.T { return b.T{struct{ Y int }{1}, 1} }",
		"elided":     "func F() []*b.T { return []*b.T{{struct{ Y int }{1}, 1}} }",
		"param":      "func F() error { return b.New().Take(b.V) }",
		"result":     "func F() int { x, _ := b.Two(); return x.Y }",
		"generic":    "func F() int { return len(b.Each(1)) }",
		"variable":   "func F() int { return b.V.Y }",
		"named":      "func F() b.D { return b.D{Y: 1} }",
		"alias":      "func F(a b.Alias) int { return a.Y }",
		"array":      "func F() b.Arr { return b.Arr{1, 2} }",
		"list":       "func F() b.List { return b.List{{Y: 1}} }",
		"argument":   "func F(x b.Box[b.D]) int { return x.V.Y }",
		"method":     "func F(d b.Doer) error { return d.Do(b.V) }",
		"embedding":  "type E struct{ b.T }\n\nfunc F(e E) int { return e.F.Y }",
		"indirect":   "func F() int { return field.V.Y }",
		"constraint": "func F[S b.Seq](s S) {\n\tfor range s {\n\t}\n}",
	}
	sound := map[string]string{
		"other":     "func F() int { return b.New().OK }",
		"literal":   "func F() b.T { return b.T{OK: 1} }",
		"call":      "func F(t b.T) error { return t.Close() }",
		"recursive": "func F(t b.Tree) int { return len(t) }",
		"box":       "func F(x b.Box[int]) int { return x.V }",
		"shape":     "func F(d b.Doer) error { return d.Close() }",
		"embedded":  "type E struct{ b.T }\n\nfunc F(e E) int { return e.OK }",
		"old":       "type D struct{}\n\nfunc Use(b.T) {}\n\nfunc New() *D { return &D{} }\n\n// Old is old.\n//\n// Deprecated: use New.\nfunc Old() {}",
		"caller":    "func F() { old.Old() }",
	}
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "b/b.go": decls}
	for _, uses := range []map[string]string{broken, sound} {
		for name, src := range uses {
			files[name+"/p.go"] = fmt.Sprintf("package %s\n\nimport \"example.com/m/b\"\n\n%s\n\nfunc unused() {}\n", name, src)
		}
	}
	files["field/v.go"] = "package field\n\nimport \"example.com/m/b\"\n\nvar V = b.New().F\n"
	files["indirect/p.go"] = strings.ReplaceAll(files["indirect/p.go"], "m/b", "m/field")
	files["caller/p.go"] = strings.ReplaceAll(files["caller/p.go"], "m/b", "m/old")

	run := func(t *testing.T, dir, cacheDir, pattern string) (found, unused, skipped []string) {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{pattern}, Config: cfg, CacheDir: cacheDir})
		if err != nil {
			t.Fatal(err)
		}
		for _, err := range res.Errors {
			t.Errorf("%.300s", err)
		}
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			pkg := filepath.Dir(rel)
			switch {
			case is.Rule == typecheckRule && strings.HasPrefix(is.Text, notAnalyzed):
				skipped = append(skipped, pkg)
			case strings.HasSuffix(is.Text, "(type error in example.com/m/b: b.go:4:5: undefined: X)") && pattern != "./...":
			case (is.Rule == typecheckRule || is.Rule == syntaxRule) && pkg != "b":
				t.Errorf("%s does not compile: %s", rel, is.Text)
			}
			if is.Rule == "unused/unused-object" && strings.Contains(is.Text, "unused") && pkg != "b" {
				unused = append(unused, pkg)
			}
			found = append(found, fmt.Sprintf("%s:%d:%d %s %s", rel, is.Pos.Line, is.Pos.Column, is.Rule, is.Text))
		}
		slices.Sort(found)
		slices.Sort(unused)
		slices.Sort(skipped)
		return found, unused, skipped
	}
	needMissing, needNone := slices.Sorted(maps.Keys(broken)), slices.Sorted(maps.Keys(sound))
	all := slices.Sorted(slices.Values(slices.Concat(needMissing, needNone)))

	t.Run("every rule", func(t *testing.T) {
		dir := t.TempDir()
		writeTree(t, dir, files)
		writeTree(t, dir, map[string]string{".golyze.yaml": rulesOfLinters(func(linter string) bool { return linter != "golyze" }), "b/x.go": missing})
		found, unused, skipped := run(t, dir, "", "./...")
		if !slices.ContainsFunc(found, func(s string) bool { return strings.HasSuffix(s, "undefined: X") }) {
			t.Errorf("the undefined type is not reported: %q", found)
		}
		if !slices.Equal(unused, needNone) || !slices.Equal(skipped, needMissing) {
			t.Errorf("analyzed %q, want %q\nskipped %q, want %q", unused, needNone, skipped, needMissing)
		}
	})
	t.Run("cached", func(t *testing.T) {
		dir, cacheDir := t.TempDir(), t.TempDir()
		writeTree(t, dir, files)
		writeTree(t, dir, map[string]string{".golyze.yaml": "extends: [golyze:recommended]\nrules:\n  unused/unused-object: error\n"})
		for i, src := range []string{declared, missing, declared, missing} {
			writeTree(t, dir, map[string]string{"b/x.go": src})
			for _, pattern := range []string{"./...", "./field"} {
				_, analyzed := cachetest.Check(t, fmt.Sprintf("run %d of %s", i, pattern), cacheDir, func(cacheDir string) ([]string, string) {
					found, unused, _ := run(t, dir, cacheDir, pattern)
					return found, strings.Join(unused, " ")
				})
				if want := strings.Join(all, " "); src == declared && pattern == "./..." && analyzed != want {
					t.Errorf("run %d: analyzed %q, want %q", i, analyzed, want)
				}
			}
		}
	})
	t.Run("declaring package not linted", func(t *testing.T) {
		dir := t.TempDir()
		writeTree(t, dir, files)
		writeTree(t, dir, map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n", "b/x.go": missing})
		if _, _, skipped := run(t, dir, "", "./field"); !slices.Equal(skipped, []string{"field"}) {
			t.Errorf("field was not analyzed, and nothing says so")
		}
		if found, _, _ := run(t, dir, "", "./caller"); !slices.ContainsFunc(found, func(s string) bool { return strings.Contains(s, "staticcheck/SA1019") }) {
			t.Errorf("caller uses what old declares as deprecated, got %q", found)
		}
	})
	t.Run("where the use is", func(t *testing.T) {
		t.Setenv("CGO_ENABLED", "1")
		const (
			use       = "package c\n\nimport \"example.com/m/b\"\n\nfunc NAME() { _ = b.New().F.Y }\n"
			cgo       = "package c\n\n// int one(void) { return 1; }\nimport \"C\"\n\nimport \"example.com/m/b\"\n\nfunc F() C.int { _ = b.New().F; return C.one() }\n"
			generated = "// Code generated by x. DO NOT EDIT.\n\n"
		)
		in := func(name string) string { return strings.Replace(use, "NAME", name, 1) }
		for _, test := range []struct {
			name, yaml string
			files      map[string]string
			want       []string
		}{
			{"an ignored file first", "ignores: [c/a.go]\n", map[string]string{"c/a.go": in("A"), "c/z.go": in("Z")}, []string{"c/z.go:5"}},
			{"cgo", "", map[string]string{"c/a.go": cgo, "c/z.go": in("Z")}, []string{"c/a.go:8"}},
			{"an ignored cgo file first", "ignores: [c/a.go]\n", map[string]string{"c/a.go": cgo, "c/z.go": in("Z")}, []string{"c/z.go:5"}},
			{"a generated file first", "", map[string]string{"c/a.go": generated + in("A"), "c/z.go": in("Z")}, []string{"c/z.go:5"}},
			{"only a generated file", "", map[string]string{"c/a.go": generated + in("A"), "c/z.go": "package c\n"}, []string{"c/a.go:7"}},
			{"under a line directive", "", map[string]string{"c/a.go": strings.Replace(in("A"), "func", "//line a.tmpl:1\nfunc", 1)}, []string{"c/a.go:6"}},
			{"only ignored files", "ignores: [c/**]\n", map[string]string{"c/a.go": in("A")}, nil},
			{"beside a syntax error", "", map[string]string{"c/a.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc F() int {\n\tx :=\n\treturn b.New().OK\n}\n"}, nil},
			{"beside an error of the go command", "", map[string]string{"c/a.go": in("A"), "c/z.go": "package c\n\nimport _ \"embed\"\n\n//go:embed dist\nvar dist string\n"}, []string{"c/a.go:5"}},
			{"an inline constraint", "", map[string]string{"c/a.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc F[A ~[]b.D](a A) int { return len(a) }\n"}, []string{"c/a.go:5"}},
			{"a blank label", "", map[string]string{"c/a.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc F() int {\n_:\n\tfor {\n\t\treturn b.New().OK\n\t}\n}\n"}, nil},
		} {
			t.Run(test.name, func(t *testing.T) {
				// cgo names files by their real path.
				dir, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				writeTree(t, dir, map[string]string{"go.mod": files["go.mod"], "b/b.go": decls, "b/x.go": missing, ".golyze.yaml": test.yaml + "rules:\n  unused/unused-object: error\n"})
				writeTree(t, dir, test.files)
				cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
				if err != nil {
					t.Fatal(err)
				}
				res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
				if err != nil || len(res.Errors) > 0 {
					t.Fatal(err, res.Errors)
				}
				var got []string
				for _, is := range res.Issues {
					if strings.HasPrefix(is.Text, notAnalyzed) {
						rel, _ := filepath.Rel(dir, is.Pos.Filename)
						got = append(got, fmt.Sprintf("%s:%d", rel, is.Pos.Line))
					}
				}
				if !slices.Equal(got, test.want) {
					t.Errorf("got %q, want %q", got, test.want)
				}
			})
		}
	})
}

// TestMissingTypesBack takes away the name that b finds its import a by, and
// gives it back. b has a test, so that c imports a b that is not linted, whose
// entry has only the dependencies that its source names. c calls a method of a
// type of a without importing it.
func TestMissingTypesBack(t *testing.T) {
	const a = "package a\n\ntype X struct{}\n\n// Deprecated: use nothing.\nfunc (X) Old() {}\n"
	for name, edited := range map[string]string{
		"file deleted":           "",
		"file left out":          "//go:build never\n\n" + a,
		"package clause changed": strings.Replace(a, "package a", "package z", 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, map[string]string{
				"go.mod":       "module example.com/m\n\ngo 1.27\n",
				".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
				"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\ntype T struct{ F a.X }\n\nfunc New() T { return T{} }\n",
				"b/b_test.go":  "package b\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) { t.Log(New()) }\n",
				"c/c.go":       "package c\n\nimport \"example.com/m/b\"\n\nfunc F() { b.New().F.Old() }\n",
			})
			for i, src := range []string{a, edited, a, edited, a} {
				if src != "" {
					writeTree(t, dir, map[string]string{"a/a.go": src})
				} else if err := os.Remove(filepath.Join(dir, "a", "a.go")); err != nil {
					t.Fatal(err)
				}
				want := "staticcheck/SA1019"
				if src != a {
					want = "this package was not analyzed"
				}
				for _, run := range []string{"after the edit", "without a change"} {
					fresh, _ := cachetest.Check(t, fmt.Sprintf("edit %d, %s", i, run), cacheDir, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) })
					if !slices.ContainsFunc(fresh, func(s string) bool { return strings.HasPrefix(s, "c/c.go") && strings.Contains(s, want) }) {
						t.Fatalf("edit %d: on an empty cache, no %q in c: %q", i, want, fresh)
					}
				}
			}
		})
	}
}

// TestErrorsFromMissingTypes lints packages in which go/types reports an error
// about correct code, because another package declares something with a type
// that does not exist. The code in own is wrong all the same.
func TestErrorsFromMissingTypes(t *testing.T) {
	const decls = `package b

import (
	"unsafe"

	"example.com/m/z"
)

type (
	T struct {
		z.NAME
		OK int
	}
	Named interface {
		z.I_NAME
		Close() error
	}
	Number interface{ z.N_NAME }
	Fn     func(z.NAME)
	Row    struct{ A, B z.NAME }
	Doer   struct{}
	Taker  interface{ Do(z.NAME) }
	Pair   struct{ T Taker }
	Labels z.M_NAME
	Config struct{ M z.NAME }
)

func (Doer) Do(z.NAME) {}

func Take(Taker) {}

func Get() *T { return nil }

const (
	Max         = z.C_NAME
	Typed uint  = z.C_NAME
	Size        = unsafe.Sizeof(Row{})
	Len uintptr = unsafe.Sizeof(Row{})
)

var (
	Bytes [Size]byte
	Rest  [Len - 24]byte
)
`
	correct := map[string]string{
		"method":      "func F() { b.Get().Lock() }",
		"value":       "func F(t b.T) func() { return t.Lock }",
		"field":       "type U struct{ *b.T }\n\nfunc F(u U) int { return u.Y }",
		"underlying":  "type U b.T\n\nfunc F(u U) int { return u.Y }",
		"iface":       "func F(n b.Named) string { return n.Name() }",
		"implements":  "type U struct{ b.Named }\n\nvar _ interface{ Name() string } = U{}",
		"operator":    "func F[N b.Number](a, b N) N { return a + b }",
		"function":    "func F(f func(z.Z)) b.Fn { return f }",
		"unkeyed":     "type U struct{ f b.Fn }\n\nfunc F(f func(z.Z)) U { return U{f} }",
		"conversion":  "type U struct{ A, B z.Z }\n\nfunc F(r b.Row) U { return U(r) }",
		"signature":   "var _ interface{ Do(z.Z) } = b.Doer{}",
		"argument":    "type U struct{}\n\nfunc (U) Do(z.Z) {}\n\nfunc F() { b.Take(U{}) }",
		"element":     "type U struct{}\n\nfunc (U) Do(z.Z) {}\n\nvar P = b.Pair{U{}}",
		"converted":   "type U struct{}\n\nfunc (U) Do(z.Z) {}\n\nvar V = b.Taker(U{})",
		"key":         "func F() b.Labels {\n\tname := \"x\"\n\treturn b.Labels{name: 1, z.Key: 2}\n}",
		"length":      "var A [b.Max]int",
		"typedLength": "const N = b.Typed\n\nvar A [N]int",
		"typedValue":  "func F() []int { return make([]int, b.Typed) }",
		"size":        "var A [b.Size - 24]byte",
		"typedSize":   "var A [b.Len - 24]byte",
		"sizeOfArray": "var A [32]byte = b.Bytes",
		"sizeInCase":  "func F(n uintptr) bool {\n\tswitch n {\n\tcase b.Size, 16:\n\t\treturn true\n\t}\n\treturn false\n}",
		"indirect":    "var A [sized.Z - 24]byte",
	}
	files := map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  unused/unused-object: error\n",
		"z/z.go": `package z

type Z struct{ Y, X int }

func (Z) Lock() {}

type I_Z interface{ Name() string }

type N_Z interface{ ~int | ~string }

const C_Z = 4

type M_Z map[string]int

const Key = "k"
`,
		"sized/z.go": "package sized\n\nimport (\n\t\"unsafe\"\n\n\t\"example.com/m/b\"\n)\n\nconst Z = unsafe.Sizeof(b.Row{})\n",
		"own/r/r.go": "package r\n\nimport \"unsafe\"\n\ntype A struct{ B [unsafe.Sizeof(B{})]int }\n\ntype B struct{ A A }\n",
		"own/p.go": `package own

import (
	"strconv"

	"example.com/m/b"
)

type U struct {
	c *b.Config
	s string
}

func Undefined(t *b.T) { t.Lock(undefined) }

func Selector(t *b.T, u U) {
	t.Lock()
	u.Lock()
}

func Mismatch(t *b.T) string { return t.OK }

func Result(t *b.T) int {
	t.Lock()
}

func Package() int { return strconv.Itoa(1) }

func Builtin() string { return len("x") }

func Unused(t *b.T) { x := t.OK }

func (u U) Convert(err error) { u.s = string(err) }
`,
	}
	for name, src := range correct {
		imports := "import \"example.com/m/b\"\n"
		if strings.Contains(src, "z.") {
			imports += "import \"example.com/m/z\"\n"
		}
		if name == "indirect" {
			imports = "import \"example.com/m/sized\"\n"
		}
		files[name+"/p.go"] = fmt.Sprintf("package %s\n\n%s\n%s\n", name, imports, src)
	}
	own := []string{
		"own/p.go:14 undefined: undefined",
		"own/p.go:18 u.Lock undefined (type U has no field or method Lock)",
		"own/p.go:21 cannot use t.OK (variable of type int) as string value in return statement",
		"own/p.go:25 missing return",
		"own/p.go:27 cannot use strconv.Itoa(1) (value of type string) as int value in return statement",
		"own/p.go:29 cannot use len(\"x\") (constant 1 of type int) as string value in return statement",
		"own/p.go:31 declared and not used: x",
		"own/p.go:33 cannot convert err (variable of interface type error) to type string",
		"own/r/r.go:5 array length unsafe.Sizeof(B{}) (value of type uintptr) must be constant",
		"own/r/r.go:5 invalid recursive type A (B refers to A at r.go:7)",
	}
	slices.Sort(own)

	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, files)
	for i, name := range []string{"Z", "Missing", "Z", "Missing"} {
		writeTree(t, dir, map[string]string{"b/b.go": strings.ReplaceAll(decls, "NAME", name)})
		var skipped, errs []string
		cachetest.Check(t, fmt.Sprintf("run %d", i), cacheDir, func(cacheDir string) ([]string, string) {
			cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
			if err != nil || len(res.Errors) > 0 {
				t.Fatal(err, res.Errors)
			}
			var all []string
			skipped, errs = nil, nil
			for _, is := range res.Issues {
				rel, _ := filepath.Rel(dir, is.Pos.Filename)
				line := fmt.Sprintf("%s:%d %s", rel, is.Pos.Line, is.Text)
				all = append(all, line)
				switch {
				case strings.HasPrefix(is.Text, "this package was not analyzed, because "):
					skipped = append(skipped, filepath.Dir(rel))
				case is.Rule == typecheckRule && !strings.HasPrefix(is.Text, "undefined: z."):
					errs = append(errs, line)
				}
			}
			slices.Sort(all)
			return all, ""
		})
		var want []string
		if name == "Missing" {
			want = append(slices.Collect(maps.Keys(correct)), "sized")
			slices.Sort(want)
		}
		slices.Sort(skipped)
		if !slices.Equal(skipped, want) {
			t.Errorf("run %d: not analyzed: %q, want %q", i, skipped, want)
		}
		slices.Sort(errs)
		if name == "Z" { // the types exist, and only own is wrong
			errs = slices.DeleteFunc(errs, func(e string) bool { return strings.HasPrefix(e, "own/") })
			if len(errs) > 0 {
				t.Errorf("run %d: errors %q, want them only in own", i, errs)
			}
		} else if !slices.Equal(errs, own) {
			t.Errorf("run %d: errors %q, want %q", i, errs, own)
		}
	}
}
