package stdversion

import (
	"go/ast"
	"go/types"
	"slices"

	"github.com/golyze/golyze/internal/third_party/xtools/internal/stdlib"
	"github.com/golyze/golyze/internal/third_party/xtools/internal/versions"
)

// TooNew reports whether the Go version of a file does not have a symbol of a package
// of the standard library. Outside of it, and where the version is not known, it is
// false.
func TooNew(info *types.Info, file *ast.File, pkgPath, name string) bool {
	version := versions.Lang(versions.FileVersion(info, file))
	return version != "" && slices.ContainsFunc(stdlib.PackageSymbols()[pkgPath], func(s stdlib.Symbol) bool {
		return s.Name == name && versions.Before(version, s.Version.String())
	})
}
