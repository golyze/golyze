// Package stdsymbols finds standard library packages by what they export, for
// golyze's own code, which cannot import the table that has it.
package stdsymbols

import (
	"maps"
	"path"
	"slices"
	"sync"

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

// All returns the import paths of the standard library's packages, sorted.
var All = sync.OnceValue(func() []string {
	return slices.Sorted(maps.Keys(stdlib.PackageSymbols()))
})

var exports sync.Map // import path → map[string]bool

// Exports returns the exported names of the standard library package at
// importPath, of every release golyze knows, or nil when there is none. The
// value tells a package-level name from a field and from a method, which is
// written (T).M, without * and type parameters.
func Exports(importPath string) map[string]bool {
	if names, ok := exports.Load(importPath); ok {
		return names.(map[string]bool)
	}
	symbols, ok := stdlib.PackageSymbols()[importPath]
	if !ok {
		return nil
	}
	names := map[string]bool{}
	for _, s := range symbols {
		switch s.Kind {
		case stdlib.Field:
			_, field := s.SplitField()
			names[field] = names[field]
		case stdlib.Method:
			_, recv, method := s.SplitMethod()
			names["("+recv+")."+method] = false
		default:
			names[s.Name] = true
		}
	}
	got, _ := exports.LoadOrStore(importPath, names)
	return got.(map[string]bool)
}

// Added returns, for each package-level name of the standard library package
// at importPath, the minor version of the release that added it.
func Added(importPath string) map[string]int {
	out := map[string]int{}
	for _, s := range stdlib.PackageSymbols()[importPath] {
		if s.Kind != stdlib.Field && s.Kind != stdlib.Method {
			out[s.Name] = int(s.Version)
		}
	}
	return out
}
