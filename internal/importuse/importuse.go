// Package importuse finds what a package uses of its imports, for SSA forms that hold
// only that much of them.
package importuse

import (
	"go/types"

	"golang.org/x/tools/go/analysis"
)

// Referenced returns, per imported package, the package-level functions
// and variables the package refers to, and the type names of the methods
// it refers to.
func Referenced(pass *analysis.Pass) map[*types.Package][]types.Object {
	seen := map[types.Object]bool{}
	out := map[*types.Package][]types.Object{}
	add := func(obj types.Object) {
		if obj.Pkg() == nil || obj.Pkg() == pass.Pkg || obj.Parent() != obj.Pkg().Scope() || seen[obj] {
			return
		}
		seen[obj] = true
		out[obj.Pkg()] = append(out[obj.Pkg()], obj)
	}
	for _, obj := range pass.TypesInfo.Uses {
		switch obj := obj.(type) {
		case *types.Func:
			obj = obj.Origin()
			recv := obj.Signature().Recv()
			if recv == nil {
				add(obj)
				continue
			}
			t := recv.Type()
			if p, ok := t.(*types.Pointer); ok {
				t = p.Elem()
			}
			if n, ok := types.Unalias(t).(*types.Named); ok {
				add(n.Origin().Obj())
			}
		case *types.Var:
			add(obj)
		}
	}
	return out
}
