package check

import (
	gobuild "go/build"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/load"
)

func TestPreparse(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	a := write("a.go", "package p\n\n// F is a function.\nfunc F() { _ = 1 }\n")
	b := write("b.go", "//go:build never\n\npackage p\n")
	c := write("c_test.go", "package p\n\nfunc g() {}\n")
	bad := write("d.go", "package p\n\nfunc {\n")
	ctxt := gobuild.Default
	walk := func(fn func(string, []fs.DirEntry)) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Error(err)
		}
		fn(dir, entries)
	}
	start := func() (*Preparse, Options) {
		fset := token.NewFileSet()
		pp := StartPreparse(fset, &ctxt, 2, walk)
		pp.workers.Wait()
		return pp, Options{Fset: fset, ReadFile: os.ReadFile, Preparse: pp}
	}

	t.Run("a unit below ModeFull leaves the files", func(t *testing.T) {
		pp, o := start()
		if files, _, errs := parseFiles(o, ModeDecl, &load.Package{Sources: []string{a}}); len(files) != 1 || len(errs) != 0 {
			t.Fatalf("got %d files and errors %v", len(files), errs)
		}
		if _, _, _, ok := pp.take(a); !ok {
			t.Error("a ModeDecl unit took a preparsed file")
		}
	})

	t.Run("one ModeFull unit takes each file", func(t *testing.T) {
		pp, o := start()
		files, _, errs := parseFiles(o, ModeFull, &load.Package{Sources: []string{a, c, bad}})
		if len(files) != 3 || len(errs) != 1 {
			t.Fatalf("got %d files and errors %v, want 3 files and one error", len(files), errs)
		}
		if len(files[0].Comments) != 1 {
			t.Errorf("a.go's comments: got %d groups, want 1", len(files[0].Comments))
		}
		if _, _, _, ok := pp.take(a); ok {
			t.Error("a.go was taken twice")
		}
		again, _, _ := parseFiles(o, ModeFull, &load.Package{Sources: []string{a}})
		if len(again) != 1 || again[0] == files[0] {
			t.Error("a second unit did not parse a.go itself")
		}
	})

	t.Run("a file the build context excludes is parsed by its unit", func(t *testing.T) {
		pp, o := start()
		if _, _, _, ok := pp.take(b); ok {
			t.Fatal("b.go was preparsed")
		}
		files, _, errs := parseFiles(o, ModeFull, &load.Package{Sources: []string{b}})
		if len(files) != 1 || len(errs) != 0 {
			t.Errorf("got %d files and errors %v", len(files), errs)
		}
	})

	t.Run("a stopped preparse parses nothing more", func(t *testing.T) {
		fset := token.NewFileSet()
		pp := StartPreparse(fset, &ctxt, 2, func(fn func(string, []fs.DirEntry)) {})
		pp.Stop()
		pp.workers.Wait()
		files, _, errs := parseFiles(Options{Fset: fset, ReadFile: os.ReadFile, Preparse: pp}, ModeFull, &load.Package{Sources: []string{a}})
		if len(files) != 1 || len(errs) != 0 {
			t.Errorf("got %d files and errors %v", len(files), errs)
		}
	})
}

// Linters compare positions in different files of a package, so the order
// must not depend on what was preparsed, nor on who took it.
func TestPositionOrder(t *testing.T) {
	dir, temp := t.TempDir(), t.TempDir()
	write := func(dir, name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("package p\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// A file that a fix changed is read from a temporary directory.
	fixed := write(temp, "b.go")
	a, c, d, test := write(dir, "a.go"), write(dir, "c.go"), write(dir, "d.go"), write(dir, "a_test.go")
	names := []string{a, fixed, c, d, test}
	ctxt := gobuild.Default
	walk := func(fn func(string, []fs.DirEntry)) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Error(err)
		}
		fn(dir, entries)
	}
	for _, tt := range []struct {
		name  string
		taken []string // by another unit
		none  bool     // nothing is preparsed, as after an edit
	}{
		{name: "nothing preparsed", none: true},
		{name: "all preparsed"},
		{name: "the first file taken", taken: []string{a}},
		{name: "a file in the middle taken", taken: []string{c}},
		{name: "all but the tests taken", taken: []string{a, c, d}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := Options{Fset: token.NewFileSet(), ReadFile: os.ReadFile}
			if !tt.none {
				o.Preparse = StartPreparse(o.Fset, &ctxt, 2, walk)
				o.Preparse.workers.Wait()
			}
			for _, name := range tt.taken {
				if _, _, _, ok := o.Preparse.take(name); !ok {
					t.Fatalf("%s was not preparsed", name)
				}
			}
			files, _, errs := parseFiles(o, ModeFull, &load.Package{Sources: names})
			if len(errs) != 0 {
				t.Fatal(errs)
			}
			var last token.Pos
			for i, f := range files {
				if got := o.Fset.File(f.FileStart).Name(); got != names[i] {
					t.Errorf("file %d is %s, want %s", i, got, names[i])
				}
				if f.FileStart <= last {
					t.Errorf("%s has a position before the file ahead of it", names[i])
				}
				last = f.FileStart
			}
		})
	}
}
