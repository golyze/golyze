package stdversion

import (
	"fmt"
	"go/ast"
	"go/types"

	"github.com/golyze/golyze/internal/third_party/xtools/internal/stdlib"
	"github.com/golyze/golyze/internal/third_party/xtools/internal/versions"
)

// Newer reports each use, in files, of a standard library symbol that the Go
// version of its file does not have. Unlike Analyzer it also does so below
// go1.21: there the go line was not yet a requirement, but the code still does
// not build with that release.
func Newer(pkg *types.Package, info *types.Info, files []*ast.File, report func(*ast.Ident, string)) {
	for _, file := range files {
		version := versions.Lang(versions.FileVersion(info, file))
		if version == "" || ast.IsGenerated(file) {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				obj, ok := info.Uses[id]
				if !ok || obj.Pkg() == nil {
					return true
				}
				// tooNewStdSymbols keeps only what the standard library has, and
				// computes the rest anew for each identifier.
				if _, std := stdlib.PackageSymbols()[obj.Pkg().Path()]; std {
					if sym, ok := tooNewStdSymbols(obj.Pkg(), version)[origin(obj)]; ok {
						report(id, message(obj, sym, version, pkg.GoVersion()))
					}
				}
			}
			return true
		})
	}
}

func message(obj types.Object, sym stdlib.Symbol, fileVersion, pkgVersion string) string {
	return fmt.Sprintf("%s.%s requires %v or later (%s is %s)",
		obj.Pkg().Name(), sym.Name, sym.Version,
		cond(fileVersion != pkgVersion, "file", "module"), fileVersion)
}
