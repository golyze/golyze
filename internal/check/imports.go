package check

import (
	"errors"
	"go/ast"
	"go/scanner"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/golyze/golyze/internal/load"
)

// importedID returns the ID of the package that p imports as path, and whether
// go listed that import.
func importedID(p *load.Package, path string) (string, bool) {
	if id, ok := p.ImportMap[path]; ok {
		return id, true
	}
	return path, slices.ContainsFunc(p.Imports, func(d *load.Package) bool { return d.ID == path })
}

// inImports reports whether the syntax errors of f, which are list, keep go from
// reading every import: one is in the imports or before them, or is the
// beginning of the word import. go reads up to the first other declaration, so
// it misses an import below one too.
func inImports(tf *token.File, f *ast.File, list scanner.ErrorList) bool {
	isImport := func(d ast.Decl) bool {
		gd, ok := d.(*ast.GenDecl)
		return ok && gd.Tok == token.IMPORT
	}
	end := tf.Size() + 1
	if i := slices.IndexFunc(f.Decls, func(d ast.Decl) bool { return !isImport(d) }); i >= 0 {
		if slices.ContainsFunc(f.Decls[i:], isImport) {
			return true
		}
		end = tf.Offset(f.Decls[i].Pos())
	}
	return slices.ContainsFunc(list, func(e *scanner.Error) bool {
		word, ok := strings.CutPrefix(e.Msg, "expected declaration, found ")
		return e.Pos.Offset < end || e.Pos.Offset == end && ok && word == "import"[:min(len(word), len("import"))]
	})
}

// omitForUnreadImports moves the errors of go/types that can be false to
// u.Omitted when a file has an error in its imports. go then lists none of the
// imports of that file, or not all. What they declare is unknown in the whole
// package, so a type that embeds one of their types lacks its methods, for
// example. It reports whether there is such a file.
func (u *Unit) omitForUnreadImports(fset *token.FileSet) bool {
	// "invalid syntax" is a string literal that has a syntax error too.
	invalidPath := func(e types.Error) bool {
		return strings.HasPrefix(e.Msg, "invalid import path (") && e.Msg != "invalid import path (invalid syntax)"
	}
	if !slices.ContainsFunc(u.TypeErrors, invalidPath) && !slices.ContainsFunc(u.ParseErrors, func(err error) bool {
		var pe *ParseError
		return errors.As(err, &pe) && pe.InImports
	}) {
		return false
	}
	all := u.TypeErrors
	u.TypeErrors = nil
	for _, e := range all {
		keep := invalidPath(e)
		if rest, ok := strings.CutPrefix(e.Msg, "could not import "); ok {
			path, _, _ := strings.Cut(rest, " (")
			if path == "C" {
				// Not listed either way, and an error only in a test.
				keep = strings.HasSuffix(fset.PositionFor(e.Pos, false).Filename, "_test.go")
			} else {
				_, keep = importedID(u.Pkg, path)
			}
		}
		if keep {
			u.TypeErrors = append(u.TypeErrors, e)
		} else {
			u.Omitted = append(u.Omitted, e)
		}
	}
	return true
}
