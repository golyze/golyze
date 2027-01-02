package fixguard

import (
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
)

// mapsLoop is about `for k, v := range src { dst[k] = v }`, which becomes
// `maps.Copy(dst, src)`: dst is evaluated before src then, and once.
func mapsLoop(f fix) string {
	loop, _, ok := enclosing[*ast.RangeStmt](f.at)
	entry, isEntry := f.at.Node().(*ast.IndexExpr)
	if !ok || !isEntry {
		return ""
	}
	dst, src := entry.X, loop.X
	// `m = map[K]V{}; for k, v := range src { m[k] = v }` becomes `m = maps.Collect(src)`.
	if slices.ContainsFunc(f.edits, func(e analysis.TextEdit) bool { return e.End == src.Pos() && e.Pos < loop.Pos() }) {
		if f.contains(src, dst) || !f.local(dst) {
			return "the iterator can read the map, which would still have its old entries"
		}
		return ""
	}
	if f.calls(dst) && f.calls(src) {
		return "it would call the function for the destination before the one for the source"
	}
	return ""
}

// stdIterators is about a loop over each x.At(i), which becomes one over x.All(): x is
// evaluated once then, and each element once, before its round.
func stdIterators(f fix) string {
	var limit ast.Expr
	var body inspector.Cursor
	switch loop := f.at.Node().(type) {
	case *ast.ForStmt:
		if cond, ok := loop.Cond.(*ast.BinaryExpr); ok {
			limit = cond.Y
		}
		body = f.at.ChildAt(edge.ForStmt_Body, -1)
	case *ast.RangeStmt:
		limit = loop.X
		body = f.at.ChildAt(edge.RangeStmt_Body, -1)
	default:
		return ""
	}
	of := receiver(limit)
	if of == nil {
		return ""
	}
	if len(f.assigned(body, of)) > 0 {
		return "the loop changes what it goes over"
	}
	var (
		name     string // of the element
		variable types.Object
		replaced []*ast.CallExpr
	)
	for c := range body.Preorder((*ast.CallExpr)(nil)) {
		call := c.Node().(*ast.CallExpr)
		text, ok := f.replaces(call)
		if !ok {
			continue
		}
		name, replaced = text, append(replaced, call)
		if at := receiver(call); at == nil || !f.sameNames(of, at) {
			return "the loop has different variables of the same name"
		}
		if def, ok := c.Parent().Node().(*ast.AssignStmt); ok && variable == nil {
			if id, ok := def.Lhs[0].(*ast.Ident); ok && id.Name == name {
				variable = f.info.Defs[id]
			}
		}
	}
	for c := range body.Preorder((*ast.Ident)(nil)) {
		id := c.Node().(*ast.Ident)
		if id.Name != name || slices.ContainsFunc(replaced, func(r *ast.CallExpr) bool { return r.Pos() <= id.Pos() && id.Pos() < r.End() }) {
			continue
		}
		obj := f.info.Uses[id]
		if obj != nil && obj == variable && len(replaced) > 1 && f.useOf(c) != reads {
			return "the loop changes the variable " + name + " and then takes the element again"
		}
		if obj != nil && obj.Parent() != nil && obj.Pos() < body.Node().Pos() {
			return "it declares the name " + name + ", which means something else there"
		}
	}
	return ""
}

// receiver returns x of a call x.f().
func receiver(e ast.Expr) ast.Expr {
	if call, ok := ast.Unparen(e).(*ast.CallExpr); ok {
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
			return sel.X
		}
	}
	return nil
}
