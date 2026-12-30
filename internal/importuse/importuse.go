// Package importuse finds what a package uses of its imports, for SSA forms that hold
// only that much of them.
package importuse

import (
	"go/ast"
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

// Apart reports whether files are the one that check.CheckFunction makes for a function,
// which starts where its declaration does. honnef.co/go/tools/analysis/code has the same,
// since that module cannot import this one.
func Apart(files []*ast.File) bool {
	return len(files) == 1 && len(files[0].Decls) == 1 && files[0].Package == files[0].Decls[0].Pos()
}

// Undeclared returns the functions, methods and variables of the package itself that the
// files refer to but do not declare. Only an analysis of a part of the package has some.
func Undeclared(pass *analysis.Pass) []types.Object {
	if !Apart(pass.Files) {
		return nil
	}
	return Missing(pass)
}

// Missing is Undeclared for the files of any part of the package.
func Missing(pass *analysis.Pass) []types.Object {
	var out []types.Object
	seen := map[types.Object]bool{}
	for _, obj := range pass.TypesInfo.Defs {
		seen[obj] = true
	}
	for _, obj := range pass.TypesInfo.Uses {
		if obj.Pkg() != pass.Pkg {
			continue
		}
		switch o := obj.(type) {
		case *types.Func:
			obj = o.Origin()
			if recv := o.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
				continue
			}
		case *types.Var:
			if o.Parent() != pass.Pkg.Scope() {
				continue
			}
		default:
			continue
		}
		if !seen[obj] {
			seen[obj] = true
			out = append(out, obj)
		}
	}
	return out
}
