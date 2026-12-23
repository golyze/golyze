package cli

import (
	"fmt"
	"go/ast"
	"go/token"
	"io"
	"os"
)

// packageLine prints the line of a file's package clause, for golyze doctor.
func packageLine(w io.Writer, fset *token.FileSet, f *ast.File) {
	fmt.Fprintf(w, "package clause at line %d of the file on disk\n", fset.Position(f.Package).Line)
}

// checkReadable says why a file of the repository cannot be read.
func checkReadable(stderr io.Writer, name string) int {
	if _, err := os.Stat(name); err != nil {
		fmt.Fprintln(stderr, "golyze:", err)
		return 2
	}
	return 0
}

var _, _ = packageLine, checkReadable
