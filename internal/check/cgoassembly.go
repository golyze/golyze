package check

import (
	"github.com/golyze/golyze/internal/lazyregexp"
	"go/ast"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
)

// goAssembly is how the go command knows a file in Go's assembly language.
var goAssembly = lazyregexp.New(`(?m)^(TEXT|DATA|GLOBL)`)

// checkCgoAssembly looks for Go assembly in a package that uses cgo, where the C
// compiler gets every assembly file.
func (u *Unit) checkCgoAssembly(o Options, add func(token.Pos, string, ...any)) {
	if !u.Pkg.Cgo {
		return
	}
	at := token.NoPos
	for _, f := range u.Files {
		if i := slices.IndexFunc(f.Imports, u.isImportC); i >= 0 {
			at = f.Imports[i].Pos()
			break
		}
	}
	if !at.IsValid() { // only the tests use cgo, and go refuses that
		return
	}
	for _, name := range u.Pkg.OtherFiles {
		if !slices.Contains([]string{".s", ".S", ".sx"}, filepath.Ext(name)) {
			continue
		}
		if src, err := o.ReadFile(name); err == nil && goAssembly.Get().Match(src) {
			add(at, "package using cgo has Go assembly file %s", filepath.Base(name))
		}
	}
}

// isImportC reports whether spec, in a file that is not cgo's own, is the import of
// "C", in whose place cgo writes one of unsafe.
func (u *Unit) isImportC(spec *ast.ImportSpec) bool {
	path, _ := strconv.Unquote(spec.Path.Value)
	return path == "C" || u.Pkg.Built().Compiled && path == "unsafe" && spec.Name != nil && spec.Name.Name == "_"
}
