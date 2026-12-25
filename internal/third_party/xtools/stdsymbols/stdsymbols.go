// Package stdsymbols finds standard library packages by what they export, for
// golyze's own code, which cannot import the table that has it.
package stdsymbols

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/golyze/golyze/internal/third_party/xtools/internal/stdlib"
)

// Packages returns the import paths of the packages called name that export
// every one of symbols, sorted. A later major version, such as
// encoding/json/v2, is returned only when no other package fits.
func Packages(name string, symbols []string) []string {
	var out, later []string
	for pkg, exported := range stdlib.PackageSymbols() {
		if PackageName(pkg) != name {
			continue
		}
		has := func(symbol string) bool {
			return slices.ContainsFunc(exported, func(s stdlib.Symbol) bool {
				return s.Name == symbol && slices.Contains([]stdlib.Kind{stdlib.Type, stdlib.Func, stdlib.Var, stdlib.Const}, s.Kind)
			})
		}
		switch {
		case slices.ContainsFunc(symbols, func(s string) bool { return !has(s) }):
		case path.Base(pkg) == name:
			out = append(out, pkg)
		default:
			later = append(later, pkg)
		}
	}
	if len(out) == 0 {
		out = later
	}
	slices.Sort(out)
	return out
}

// PackageName returns the name of the standard library package at importPath.
// A later major version has the name of the element before it: math/rand/v2 is
// rand.
func PackageName(importPath string) string {
	name := path.Base(importPath)
	if v, ok := strings.CutPrefix(name, "v"); ok {
		if _, err := strconv.Atoi(v); err == nil {
			return path.Base(path.Dir(importPath))
		}
	}
	return name
}

// All returns the import paths of the standard library's packages, sorted.
var All = sync.OnceValue(func() []string {
	return slices.Sorted(maps.Keys(stdlib.PackageSymbols()))
})
