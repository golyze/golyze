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
	"github.com/golyze/golyze/internal/linters"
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
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
		var yaml strings.Builder
		yaml.WriteString("rules:\n")
		for _, l := range linters.All() {
			for _, chk := range l.Checks {
				// gomoddirectives keeps the main modules of the first directory it
				// runs in, which other tests need to be theirs.
				if l.Name != "golyze" && l.Name != "gomoddirectives" {
					fmt.Fprintf(&yaml, "  %s: error\n", chk.ID())
				}
			}
		}
		dir := t.TempDir()
		writeTree(t, dir, files)
		writeTree(t, dir, map[string]string{"golyze.yaml": yaml.String(), "b/x.go": missing})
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
		writeTree(t, dir, map[string]string{"golyze.yaml": "extends: [golyze:recommended]\nrules:\n  unused/unused-object: error\n"})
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
		writeTree(t, dir, map[string]string{"golyze.yaml": "rules:\n  staticcheck/SA1019: error\n", "b/x.go": missing})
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
			{"an inline constraint", "", map[string]string{"c/a.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc F[A ~[]b.D](a A) int { return len(a) }\n"}, []string{"c/a.go:5"}},
			{"a blank label", "", map[string]string{"c/a.go": "package c\n\nimport \"example.com/m/b\"\n\nfunc F() int {\n_:\n\tfor {\n\t\treturn b.New().OK\n\t}\n}\n"}, nil},
		} {
			t.Run(test.name, func(t *testing.T) {
				// cgo names files by their real path.
				dir, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				writeTree(t, dir, map[string]string{"go.mod": files["go.mod"], "b/b.go": decls, "b/x.go": missing, "golyze.yaml": test.yaml + "rules:\n  unused/unused-object: error\n"})
				writeTree(t, dir, test.files)
				cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
				if err != nil {
					t.Fatal(err)
				}
				res, err := Run(Options{Dir: dir, Patterns: []string{"./c"}, Config: cfg})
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
	const a = "package a\n\ntype X struct{}\n\nfunc (X) Old() error { return nil }\n"
	for name, edited := range map[string]string{
		"file deleted":           "",
		"file left out":          "//go:build never\n\n" + a,
		"package clause changed": strings.Replace(a, "package a", "package z", 1),
	} {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.27\n",
				"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n",
				"b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\ntype T struct{ F a.X }\n\nfunc New() T { return T{} }\n",
				"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) { t.Log(New()) }\n",
				"c/c.go":      "package c\n\nimport \"example.com/m/b\"\n\nfunc F() { b.New().F.Old() }\n",
			})
			for i, src := range []string{a, edited, a, edited, a} {
				if src != "" {
					writeTree(t, dir, map[string]string{"a/a.go": src})
				} else if err := os.Remove(filepath.Join(dir, "a", "a.go")); err != nil {
					t.Fatal(err)
				}
				want := "errcheck/unchecked-error"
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
