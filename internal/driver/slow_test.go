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

// TestSlowTypeCheck checks that a type check is reported while it goes on,
// once, when it takes longer than SlowAfter, and not when it returns before.
func TestSlowTypeCheck(t *testing.T) {
	dir := t.TempDir()
	pkg := func(name string) *load.Package {
		path := filepath.Join(dir, name+".go")
		if err := os.WriteFile(path, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return &load.Package{ID: name, PkgPath: name, Name: "p", ImportMap: map[string]string{}, Sources: []string{path}}
	}
	slow, quick := pkg("slow"), pkg("quick")
	synctest.Test(t, func(t *testing.T) {
		var reported []string
		g := &load.Graph{ByID: map[string]*load.Package{"slow": slow, "quick": quick}, Roots: []*load.Package{slow, quick}}
		res := Run(g, Options{
			Fset: token.NewFileSet(), Roots: g.Roots, Procs: 2,
			// The type check asks Refers before it returns.
			Refers: func(p *load.Package) bool {
				if p == quick {
					time.Sleep(time.Second)
					return true
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				if !slices.Equal(reported, []string{"slow"}) {
					t.Errorf("reported %q before the type check returned", reported)
				}
				return true
			},
			Slow: func(a *analysis.Analyzer, p *load.Package) {
				if a != nil {
					t.Errorf("analyzer %s, want none", a.Name)
				}
				reported = append(reported, p.ID)
			},
			SlowAfter: 10 * time.Second,
		})
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		if !slices.Equal(reported, []string{"slow"}) {
			t.Errorf("reported %q, want the slow type check once", reported)
		}
	})
}

// TestSlow checks that a run of an analyzer is reported while it goes on,
// once, when it takes longer than SlowAfter, and not when it returns before.
func TestSlow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(path, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		p := &load.Package{ID: "p", PkgPath: "p", Name: "p", ImportMap: map[string]string{}, Sources: []string{path}}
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
