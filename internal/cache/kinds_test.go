package cache

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// Whoever stores something in the cache gets its path from this package, whose
// kinds Trim removes. A path put together elsewhere is not removed. The tests
// of internal/cli look at what is stored, but only by what they run.
func TestPathsInTheCache(t *testing.T) {
	root := filepath.Join("..", "..")
	parsed := 0
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "third_party" || path == filepath.Join(root, "bench")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		parsed++
		for _, pos := range cachePaths(f) {
			t.Errorf("%s: a path in the cache directory: add a DirKind or a Kind to internal/cache/kinds.go, or the entry is never removed", fset.Position(pos))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if parsed < 50 {
		t.Errorf("looked at %d files only", parsed)
	}

	f, err := parser.ParseFile(token.NewFileSet(), "", "package p\n\nvar a, b, c = filepath.Join(cacheDir, `x`), filepath.Join(o.CacheDir, `x`), filepath.Join(dir, `x`)\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(cachePaths(f)); n != 2 {
		t.Errorf("found %d paths, want 2", n)
	}
}

// cachePaths finds the calls of filepath.Join on what golyze calls cacheDir.
func cachePaths(f *ast.File) []token.Pos {
	var out []token.Pos
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		fun, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || fun.Sel.Name != "Join" {
			return true
		}
		var name string
		switch dir := call.Args[0].(type) {
		case *ast.Ident:
			name = dir.Name
		case *ast.SelectorExpr:
			name = dir.Sel.Name
		}
		if strings.EqualFold(name, "cacheDir") {
			out = append(out, call.Pos())
		}
		return true
	})
	return out
}
