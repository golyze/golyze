package linters

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// goSourceFile reports whether a file's position, with //line directives
// applied but falling back to the real file for non-Go targets (cgo), is a
// Go file; golangci-lint skips the others in these linters.
func goSourceFile(pass *analysis.Pass, f *ast.File) (token.Position, bool) {
	pos := pass.Fset.PositionFor(f.Pos(), true)
	if filepath.Ext(pos.Filename) != ".go" {
		pos = pass.Fset.PositionFor(f.Pos(), false)
	}
	return pos, filepath.Ext(pos.Filename) == ".go"
}

// isCgoOutput reports whether a file of a pass, by its name without //line
// directives, is what cgo made of one that imports "C". The copies in the go
// command's build cache have no .go suffix.
func isCgoOutput(name string) bool {
	return !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, ".cgo1.go")
}

// endOfLine is the position of the end of a 1-based line, which is the end
// of the file for a last line without a newline.
func endOfLine(f *token.File, line int) token.Pos {
	if line >= f.LineCount() {
		return f.Pos(f.Size())
	}
	return f.LineStart(line+1) - 1
}
