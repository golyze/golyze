package linters

import (
	"go/ast"
	"go/parser"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inline"

	"github.com/golyze/golyze/internal/third_party/xtools/stdversion"
)

// govet/inline reports a call that it cannot inline, with the reason and no fix, such
// as that the function is written for a later Go than the file. go fix, which it is
// made for, prints only fixes. It also proposes a constant or type of the standard
// library that the Go version of the file does not have.
func init() {
	run := inline.Analyzer.Run
	inline.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			// What is wrong with a directive has no fix either, and is for its author.
			if len(d.SuggestedFixes) == 0 && !strings.HasPrefix(d.Message, "invalid ") || writesTooNew(pass, d) {
				return
			}
			pass.Report(d)
		}
		return run(&p)
	}
}

// writesTooNew reports whether a fix of a diagnostic writes the name of something in the
// standard library that the Go version of its file does not have.
func writesTooNew(pass *analysis.Pass, d analysis.Diagnostic) bool {
	i := slices.IndexFunc(pass.Files, func(f *ast.File) bool { return f.FileStart <= d.Pos && d.Pos < f.FileEnd })
	if i < 0 {
		return false
	}
	file := pass.Files[i]
	for _, fix := range d.SuggestedFixes {
		for _, e := range fix.TextEdits {
			expr, err := parser.ParseExpr(string(e.NewText))
			if err != nil {
				continue // such as an import
			}
			tooNew := false
			ast.Inspect(expr, func(n ast.Node) bool {
				if sel, ok := n.(*ast.SelectorExpr); ok {
					if x, ok := sel.X.(*ast.Ident); ok {
						tooNew = tooNew || stdversion.TooNew(pass.TypesInfo, file, importedAs(pass, file, fix, x.Name), sel.Sel.Name)
					}
				}
				return true
			})
			if tooNew {
				return true
			}
		}
	}
	return false
}

// importedAs returns the path that a file imports under a name, once it has the edits of
// a fix, or "".
func importedAs(pass *analysis.Pass, file *ast.File, fix analysis.SuggestedFix, name string) string {
	if scope := pass.TypesInfo.Scopes[file]; scope != nil {
		if pkg, ok := scope.Lookup(name).(*types.PkgName); ok {
			return pkg.Imported().Path()
		}
	}
	for _, e := range fix.TextEdits {
		_, rest, _ := strings.Cut(string(e.NewText), `"`)
		quoted, _, ok := strings.Cut(rest, `"`)
		if path, err := strconv.Unquote(`"` + quoted + `"`); ok && err == nil && (path == name || strings.HasSuffix(path, "/"+name)) {
			return path
		}
	}
	return ""
}
