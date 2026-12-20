package engine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/wadackel/golyze/internal/config"
)

// TestDependencyFacts checks that facts a dependency outside the module
// provides still reach the roots when dependencies are checked without
// function bodies: deprecation and enum facts from declarations, inline and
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

type E int

const (
	A E = iota
	B
)
`,
		"m/go.mod":      "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ../dep\n",
		"m/golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  govet/inline: error\n  modernize/newexpr: error\n  exhaustive/non-exhaustive: error\n",
		"m/r/r.go": `package r

import d "example.com/dep"

func F(e d.E) int {
	d.Old()
	_ = d.Ptr(1)
	switch e {
	case d.A:
	}
	return d.Inl(1)
}
`,
	})
	dir := filepath.Join(root, "m")
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
		"exhaustive/non-exhaustive: missing cases in expression switch: d.B",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q in:\n%s", want, all)
		}
	}
}
