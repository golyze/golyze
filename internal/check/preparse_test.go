package check

import (
	gobuild "go/build"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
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
		if files, errs := parseFiles(o, ModeDecl, []string{a}); len(files) != 1 || len(errs) != 0 {
			t.Fatalf("got %d files and errors %v", len(files), errs)
		}
		if _, _, ok := pp.take(a); !ok {
			t.Error("a ModeDecl unit took a preparsed file")
		}
	})

	t.Run("one ModeFull unit takes each file", func(t *testing.T) {
		pp, o := start()
		files, errs := parseFiles(o, ModeFull, []string{a, c, bad})
		if len(files) != 3 || len(errs) != 1 {
			t.Fatalf("got %d files and errors %v, want 3 files and one error", len(files), errs)
		}
		if len(files[0].Comments) != 1 {
			t.Errorf("a.go's comments: got %d groups, want 1", len(files[0].Comments))
		}
		if _, _, ok := pp.take(a); ok {
			t.Error("a.go was taken twice")
		}
		again, _ := parseFiles(o, ModeFull, []string{a})
		if len(again) != 1 || again[0] == files[0] {
			t.Error("a second unit did not parse a.go itself")
		}
	})

	t.Run("a file the build context excludes is parsed by its unit", func(t *testing.T) {
		pp, o := start()
		if _, _, ok := pp.take(b); ok {
			t.Fatal("b.go was preparsed")
		}
		files, errs := parseFiles(o, ModeFull, []string{b})
		if len(files) != 1 || len(errs) != 0 {
			t.Errorf("got %d files and errors %v", len(files), errs)
		}
	})

	t.Run("a stopped preparse parses nothing more", func(t *testing.T) {
		fset := token.NewFileSet()
		pp := StartPreparse(fset, &ctxt, 2, func(fn func(string, []fs.DirEntry)) {})
		pp.Stop()
		pp.workers.Wait()
		files, errs := parseFiles(Options{Fset: fset, ReadFile: os.ReadFile, Preparse: pp}, ModeFull, []string{a})
		if len(files) != 1 || len(errs) != 0 {
			t.Errorf("got %d files and errors %v", len(files), errs)
		}
	})
}
