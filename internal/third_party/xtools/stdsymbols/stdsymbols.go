// Package stdsymbols finds standard library packages by what they export, for
// golyze's own code, which cannot import the table that has it.
package stdsymbols

import (
	"path"
	"slices"

	"github.com/golyze/golyze/internal/third_party/xtools/internal/stdlib"
)

// Packages returns the import paths of the packages called name that export
// every one of symbols, sorted.
func Packages(name string, symbols []string) []string {
	var out []string
	for pkg, exported := range stdlib.PackageSymbols() {
		if path.Base(pkg) != name {
			continue
		}
		has := func(symbol string) bool {
			return slices.ContainsFunc(exported, func(s stdlib.Symbol) bool {
				return s.Name == symbol && slices.Contains([]stdlib.Kind{stdlib.Type, stdlib.Func, stdlib.Var, stdlib.Const}, s.Kind)
			})
		}
		if !slices.ContainsFunc(symbols, func(s string) bool { return !has(s) }) {
			out = append(out, pkg)
		}
	}
	slices.Sort(out)
	return out
}
