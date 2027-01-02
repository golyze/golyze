package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// A type error in a package outside the targets is at the imports that lead to it,
// since go build of the target fails. Its importers are analyzed. What the cache
// has of a run with other targets, or from before an edit, changes nothing.
func TestTypeErrorOutsideTargets(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, root, map[string]string{
		"lib/go.mod":     "module example.com/lib\n\ngo 1.27\n",
		"m/go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
		"m/.golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
		"m/a/a.go":       "package a\n\nimport \"example.com/m/b\"\n\nfunc F(x b.T) bool { return x == x }\n",
		"m/b/b.go":       "package b\n\nimport \"example.com/lib\"\n\ntype T = lib.T\n",
		"m/b/b_test.go":  "package b\n",
	})
	dir := filepath.Join(root, "m")
	const sound, finding = "package lib\n\ntype T int\n", "a/a.go:5:29 staticcheck/SA4000 SA4000: identical expressions on the left and right side of the '==' operator"
	inB := func(why string) string {
		return "b/b.go:3:8 golyze/typecheck could not import example.com/lib (type error in example.com/lib: lib.go:" + why + ")"
	}
	inA := func(why string) string {
		return "a/a.go:3:8 golyze/typecheck could not import example.com/m/b (type error in example.com/lib: lib.go:" + why + ")"
	}
	const undefined = "5:7: undefined: no"
	for _, tc := range []struct {
		lib, pattern string
		want         []string
	}{
		{sound, "./...", []string{finding}},
		{sound + "\nvar V no\n", "./...", []string{finding, inB(undefined)}},
		{sound + "\nvar V no\n", "./a", []string{inA(undefined), finding}},
		{sound + "\nvar V no\n", "./...", []string{finding, inB(undefined)}},
		{sound + "\n\nvar V no\n", "./a", []string{inA("6:7: undefined: no"), finding}},
		{sound, "./a", []string{finding}},
		// Nothing tells, as golyze does not read the function bodies of a dependency.
		{sound + "\nfunc f() { no() }\n", "./a", []string{finding}},
		{sound, "./...", []string{finding}},
	} {
		writeTree(t, root, map[string]string{"lib/lib.go": tc.lib})
		for _, run := range []string{"after the edit", "without a change"} {
			got, _ := cachetest.Check(t, run, cacheDir, func(cacheDir string) ([]string, string) {
				out, log, err := tryTree(t, dir, cacheDir, tc.pattern)
				if err != nil {
					t.Fatal(err)
				}
				return out, log
			})
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("%s, %s, lib.go %q: got\n%s\nwant\n%s", tc.pattern, run, tc.lib, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		}
	}
}

// A rule whose facts come from function bodies has a dependency checked with them. An
// error there is then at the imports as well, also when an edit brings it into code that
// the cache has.
func TestTypeErrorInBodyOutsideTargets(t *testing.T) {
	root, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/newexpr: error\n",
		"a/a.go":       "package a\n\nimport \"example.com/m/b\"\n\nvar A = b.B\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/c\"\n\nvar B = c.C\n",
	})
	// newexpr has a fact about ptr, and reads the bodies of a package with such a function.
	const sound = "package c\n\nvar C = 1\n\nfunc ptr(x int) *int { return &x }\n\nvar _ = ptr\n"
	const finding = "a/a.go:3:8 golyze/typecheck could not import example.com/m/b (type error in example.com/m/c: c.go:9:12: undefined: no)"
	for _, tc := range []struct{ c, want string }{
		{sound, ""},
		{sound + "\nfunc f() { no() }\n", finding},
		{sound, ""},
	} {
		writeTree(t, root, map[string]string{"c/c.go": tc.c})
		for _, run := range []string{"after the edit", "without a change"} {
			got, _ := cachetest.Check(t, run, cacheDir, func(cacheDir string) ([]string, string) {
				out, log, err := tryTree(t, root, cacheDir, "./a")
				if err != nil {
					t.Fatal(err)
				}
				return out, log
			})
			if strings.Join(got, "\n") != tc.want {
				t.Fatalf("%s, c.go %q: got %q, want %q", run, tc.c, got, tc.want)
			}
		}
	}
}
