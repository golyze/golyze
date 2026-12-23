package driver

import (
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/load"
)

// TestSlow checks that a run of an analyzer is reported while it goes on,
// once, when it takes longer than SlowAfter, and not when it returns before.
func TestSlow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p := &load.Package{ID: "p", PkgPath: "p", Name: "p", ImportMap: map[string]string{}, GoFiles: []string{path}}
		var reported []string
		sleep := func(name string, d time.Duration) *analysis.Analyzer {
			return &analysis.Analyzer{Name: name, Run: func(*analysis.Pass) (any, error) {
				time.Sleep(d)
				if name == "slow" {
					synctest.Wait()
					if !slices.Equal(reported, []string{"slow on p"}) {
						t.Errorf("reported %q before the run returned", reported)
					}
				}
				return nil, nil
			}}
		}
		g := &load.Graph{ByID: map[string]*load.Package{"p": p}, Roots: []*load.Package{p}}
		res := Run(g, Options{
			Fset: token.NewFileSet(), Roots: g.Roots, Procs: 2,
			Analyzers: []*analysis.Analyzer{sleep("slow", time.Minute), sleep("quick", time.Second)},
			Slow: func(a *analysis.Analyzer, p *load.Package) {
				reported = append(reported, a.Name+" on "+p.ID)
			},
			SlowAfter: 10 * time.Second,
		})
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		if !slices.Equal(reported, []string{"slow on p"}) {
			t.Errorf("reported %q, want the slow run once", reported)
		}
	})
}
