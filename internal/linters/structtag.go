package linters

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/analysis/passes/structtag"
	"golang.org/x/tools/go/ast/inspector"
)

// govet/structtag runs despite type errors and follows embedded structs
// without noting where it has been, so a type that embeds itself overflows the
// stack, which recover does not catch. Such a package does not compile, so it
// loses nothing that go vet would report when structtag skips it whole.
func init() {
	run := structtag.Analyzer.Run
	structtag.Analyzer.Run = func(pass *analysis.Pass) (any, error) {
		if hasSelfEmbedding(pass) {
			return nil, nil
		}
		return run(pass)
	}
}

// hasSelfEmbedding reports whether a struct type written in the package
// embeds, at any depth, a type that embeds itself.
func hasSelfEmbedding(pass *analysis.Pass) bool {
	// The way down is kept by generic type, since T[P] that embeds T[[]P]
	// never repeats an instance. The finished ones are kept by instance: the
	// underlying type of a generic declaration can be invalid, and so end the
	// walk, where that of an instance is not.
	above, done := map[*types.Named]bool{}, map[*types.Named]bool{}
	var cycle func(*types.Struct) bool
	cycle = func(s *types.Struct) bool {
		for f := range s.Fields() {
			if !f.Embedded() {
				continue
			}
			named, _ := types.Unalias(f.Type()).(*types.Named)
			var origin *types.Named
			if named != nil {
				if done[named] {
					continue
				}
				if origin = named.Origin(); above[origin] {
					return true
				}
				above[origin] = true
			}
			if inner, ok := f.Type().Underlying().(*types.Struct); ok && cycle(inner) {
				return true
			}
			if named != nil {
				above[origin], done[named] = false, true
			}
		}
		return false
	}
	found := false
	in := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	in.Preorder([]ast.Node{(*ast.StructType)(nil)}, func(n ast.Node) {
		if s, ok := pass.TypesInfo.Types[n.(*ast.StructType)].Type.(*types.Struct); ok && !found {
			found = cycle(s)
		}
	})
	return found
}
