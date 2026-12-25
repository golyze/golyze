package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/config"
)

// Below the directive by which cgo places its check of an exported function's
// result, its declarations hold structs that the author did not write.
func TestCgoDeclarationsOfExports(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  govet/fieldalignment: error\n",
		"p.go": `package p

// struct s { int x; };
import "C"

type T struct {
	a bool
	b *int
}

//export P
func P(id int) *C.struct_s { return nil }

//export Q
func Q(b bool) *C.struct_s { return nil }
`,
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	lint := func(t *testing.T) {
		t.Helper()
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: filepath.Join(dir, ".cache"), Fresh: true})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, fmt.Sprintf("%s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
		}
		if want := []string{"p.go:6 govet/fieldalignment"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	t.Run("cgo tool", lint)
	t.Run("go command", func(t *testing.T) {
		// golyze leaves the package to the go command then, whose cache names
		// the files of cgo otherwise.
		t.Setenv("CGO_CFLAGS_DISALLOW", "-none-of-them")
		lint(t)
	})
}
