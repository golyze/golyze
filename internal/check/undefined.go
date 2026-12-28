package check

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// Undefined returns where the name is missing that e, an error of u, says does not
// exist: the directory and the name of the package, the type whose method it would
// be or "", and the name. It returns nil for any other error.
func (u *Unit) Undefined(e types.Error) []string {
	name, undefined := strings.CutPrefix(e.Msg, "undefined: ")
	if undefined && token.IsIdentifier(name) {
		return []string{u.Pkg.Dir, u.Pkg.Name, "", name}
	}
	if u.Info == nil || !undefined && !strings.Contains(e.Msg, " undefined (type ") {
		return nil
	}
	sel := u.selector(e.Pos)
	if sel == nil {
		return nil
	}
	of, typ := u.selectedFrom(sel.X)
	switch {
	case of == nil:
		return nil
	case of == u.Types:
		return []string{u.Pkg.Dir, u.Pkg.Name, typ, sel.Sel.Name}
	case !sel.Sel.IsExported():
		return nil
	}
	for _, dep := range u.Pkg.Imports {
		if dep.PkgPath == of.Path() {
			return []string{dep.Dir, dep.Name, typ, sel.Sel.Name}
		}
	}
	return nil
}

// selectedFrom returns the package that x names, or that of the type of x and the
// name of the type.
func (u *Unit) selectedFrom(x ast.Expr) (*types.Package, string) {
	if id, ok := x.(*ast.Ident); ok {
		if name, ok := u.Info.Uses[id].(*types.PkgName); ok {
			return name.Imported(), ""
		}
	}
	t := u.Info.TypeOf(x)
	if t == nil {
		return nil, ""
	}
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return nil, ""
	}
	return named.Obj().Pkg(), named.Obj().Name()
}

// selector returns the selector expression whose selected name is at pos.
func (u *Unit) selector(pos token.Pos) *ast.SelectorExpr {
	var found *ast.SelectorExpr
	for _, f := range u.Files {
		if pos < f.FileStart || f.FileEnd <= pos {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil || pos < n.Pos() || n.End() <= pos {
				return false
			}
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Pos() == pos {
				found = sel
			}
			return found == nil
		})
	}
	return found
}
