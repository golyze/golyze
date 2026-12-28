package engine

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// TestDependencyFacts checks that facts a dependency outside the module
// provides still reach the roots when dependencies are checked without
// function bodies: deprecation facts from declarations, inline and
// newexpr facts from the bodies their syntactic tests keep.
func TestDependencyFacts(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"dep/go.mod": "module example.com/dep\n\ngo 1.27\n",
		"dep/d.go": `package d

// Deprecated: use G.
func Old() {}

//go:fix inline
func Inl(x int) int { return G(x) }

func G(x int) int { return x }

func Ptr(x int) *int { return &x }
`,
		"m/go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/.golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  govet/inline: error\n  modernize/newexpr: error\n",
		"m/r/r.go": `package r

import d "example.com/dep"

func F() int {
	d.Old()
	_ = d.Ptr(1)
	return d.Inl(1)
}
`,
	})
	dir := filepath.Join(root, "m")
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range res.Issues {
		got = append(got, is.Rule+": "+is.Text)
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"staticcheck/SA1019: SA1019: example.com/dep.Old is deprecated",
		"govet/inline: inline: Call of d.Inl should be inlined",
		"modernize/newexpr: newexpr: call of Ptr(x) can be simplified to new(x)",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
}

// govet/inline says nothing about what it cannot rewrite, as go fix does, nor proposes
// what the Go version of the module lacks.
func TestInlineReportsOnlyWhatItRewrites(t *testing.T) {
	const old = "\n// Old is New.\n//\n//go:fix inline\nfunc Old() int { return New() }\n\nfunc New() int { return 1 }\n"
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.17\n",
		".golyze.yaml": "rules:\n  govet/inline: error\n",
		"a/a.go":       "package a\n\nimport (\n\t\"io\"\n\t\"io/ioutil\"\n\t\"reflect\"\n)\n\nfunc Read(r io.Reader) ([]byte, error) { return ioutil.ReadAll(r) }\n\nvar K = reflect.Ptr\n",
		"b/b.go":       "package b\n" + old + "\nvar V = Old()\n",
		"b/c.go":       "package b\n\n// #include <stdlib.h>\nimport \"C\"\n\nfunc F() int {\n\tC.free(nil)\n\treturn Old()\n}\n",
		"c/c.go":       "package c\n\n//go:fix inline\nconst A = 1\n",
	})
	want := []string{"b/b.go:10:9 govet/inline inline: Call of b.Old should be inlined", "c/c.go:4:11 govet/inline inline: invalid //go:fix inline directive: const value is not the name of another constant"}
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.18\n"})
	want = append([]string{"a/a.go:11:9 govet/inline inline: Constant reflect.Ptr should be inlined"}, want...)
	if got, _ := lintTree(t, dir, ""); !slices.Equal(got, want) {
		t.Errorf("with go 1.18: got %q, want %q", got, want)
	}
}
