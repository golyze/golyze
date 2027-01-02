package fixguard

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
)

// enclosing returns the innermost T around c, or c itself.
func enclosing[T ast.Node](c inspector.Cursor) (T, inspector.Cursor, bool) {
	for e := range c.Enclosing() {
		if n, ok := e.Node().(T); ok {
			return n, e, true
		}
	}
	var none T
	return none, inspector.Cursor{}, false
}

// functionOf returns the body of the innermost function around c.
func functionOf(c inspector.Cursor) (inspector.Cursor, bool) {
	for e := range c.Enclosing() {
		if k := e.ParentEdgeKind(); k == edge.FuncDecl_Body || k == edge.FuncLit_Body {
			return e, true
		}
	}
	return inspector.Cursor{}, false
}

// replaces returns what the fix writes in place of a node.
func (f fix) replaces(n ast.Node) (string, bool) {
	for _, e := range f.edits {
		if e.Pos == n.Pos() && e.End == n.End() {
			return string(e.NewText), true
		}
	}
	return "", false
}

// sameExpr reports whether two expressions are written alike and their names mean the
// same.
func (p *Package) sameExpr(a, b ast.Expr) bool {
	return types.ExprString(a) == types.ExprString(b) && p.sameNames(a, b)
}

// sameNames reports whether the names in two expressions that are written alike mean
// the same.
func (p *Package) sameNames(a, b ast.Expr) bool {
	return slices.Equal(p.objects(a), p.objects(b))
}

func (p *Package) objects(e ast.Expr) []types.Object {
	var out []types.Object
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			out = append(out, p.info.ObjectOf(id))
		}
		return true
	})
	return out
}

// contains reports whether an expression has part in it, itself included.
func (p *Package) contains(e, part ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok && !found {
			found = p.sameExpr(x, part)
		}
		return !found
	})
	return found
}

// calls reports whether evaluating an expression runs code of a function or receives
// from a channel.
func (p *Package) calls(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			found = found || p.runs(n)
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		}
		return !found
	})
	return found
}

// runs reports whether a call does more than compute a value, as a conversion and some
// built-in functions do.
func (p *Package) runs(call *ast.CallExpr) bool {
	tv := p.info.Types[call.Fun]
	if tv.IsType() {
		return false
	}
	if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && tv.IsBuiltin() {
		return !slices.Contains([]string{"cap", "complex", "imag", "len", "make", "max", "min", "new", "real"}, id.Name)
	}
	return true
}

// use is how code uses a variable.
type use int

const (
	reads use = iota
	assigns
	// addresses: the code takes the address of the variable or of a part of it, so
	// an assignment can come from anywhere.
	addresses
)

// useOf says how the code around an expression that denotes a variable uses it. What a
// pointer, a slice or a map leads to is another variable.
func (p *Package) useOf(c inspector.Cursor) use {
	for ; ; c = c.Parent() {
		switch c.ParentEdgeKind() {
		case edge.ParenExpr_X:
		case edge.SelectorExpr_X:
			sel := p.info.Selections[c.Parent().Node().(*ast.SelectorExpr)]
			if sel == nil || sel.Indirect() {
				return reads
			}
			if sel.Kind() == types.MethodVal {
				recv := sel.Obj().(*types.Func).Signature().Recv().Type()
				if _, ok := recv.Underlying().(*types.Pointer); ok {
					return addresses
				}
				return reads
			}
		case edge.IndexExpr_X, edge.SliceExpr_X:
			t := p.info.TypeOf(c.Node().(ast.Expr))
			if t == nil {
				return reads
			}
			if _, ok := t.Underlying().(*types.Array); !ok {
				return reads
			}
			if c.ParentEdgeKind() == edge.SliceExpr_X {
				return addresses
			}
		case edge.AssignStmt_Lhs:
			id, ok := c.Node().(*ast.Ident)
			if c.Parent().Node().(*ast.AssignStmt).Tok != token.DEFINE || ok && p.info.Uses[id] != nil {
				return assigns
			}
			return reads
		case edge.RangeStmt_Key, edge.RangeStmt_Value:
			if c.Parent().Node().(*ast.RangeStmt).Tok == token.ASSIGN {
				return assigns
			}
			return reads
		case edge.IncDecStmt_X:
			return assigns
		case edge.UnaryExpr_X:
			if c.Parent().Node().(*ast.UnaryExpr).Op == token.AND {
				return addresses
			}
			return reads
		default:
			return reads
		}
	}
}

// usesOf returns the places below c that refer to obj, without its declaration.
func (p *Package) usesOf(c inspector.Cursor, obj types.Object) []inspector.Cursor {
	var out []inspector.Cursor
	for x := range c.Preorder((*ast.Ident)(nil)) {
		if p.info.Uses[x.Node().(*ast.Ident)] == obj {
			out = append(out, x)
		}
	}
	return out
}

// inLiteral reports whether a use of obj is in a function literal that does not declare
// it, and so can run at another time than the code around that.
func inLiteral(c inspector.Cursor, obj types.Object) bool {
	lit, _, ok := enclosing[*ast.FuncLit](c)
	return ok && obj.Pos() < lit.Pos()
}

// escapes reports whether other code than that which follows it in its function can
// read or change a variable: it belongs to the package, a function literal uses it, or
// something takes its address.
func (p *Package) escapes(obj types.Object) bool {
	at, ok := p.root.FindByPos(obj.Pos(), obj.Pos())
	if !ok || obj.Parent() == nil || obj.Parent() == obj.Pkg().Scope() {
		return true
	}
	_, scope, ok := enclosing[*ast.FuncDecl](at)
	if !ok {
		_, scope, _ = enclosing[*ast.File](at)
	}
	return slices.ContainsFunc(p.usesOf(scope, obj), func(c inspector.Cursor) bool {
		return inLiteral(c, obj) || p.useOf(c) == addresses
	})
}

// variables returns the parts of an expression that denote variables and entries of
// maps, such as x, x.f and x.f.g of x.f.g.
func (p *Package) variables(e ast.Expr) []ast.Expr {
	var out []ast.Expr
	ast.Inspect(e, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok {
			tv := p.info.Types[x]
			if _, entry := x.(*ast.IndexExpr); tv.Addressable() || entry && tv.IsValue() {
				out = append(out, x)
			}
		}
		return true
	})
	return out
}

// assigned returns the places below c that assign to a variable that an expression
// reads, as far as they write it in the same way.
func (p *Package) assigned(c inspector.Cursor, e ast.Expr) []inspector.Cursor {
	vars := p.variables(e)
	var out []inspector.Cursor
	for x := range c.Preorder((*ast.Ident)(nil), (*ast.SelectorExpr)(nil), (*ast.IndexExpr)(nil), (*ast.StarExpr)(nil)) {
		if p.useOf(x) == assigns && slices.ContainsFunc(vars, func(v ast.Expr) bool { return p.sameExpr(x.Node().(ast.Expr), v) }) {
			out = append(out, x)
		}
	}
	return out
}

// local reports whether no other code can change the variables that an expression reads
// than what follows in the function and names them.
func (p *Package) local(e ast.Expr) bool {
	for _, v := range p.variables(e) {
		switch v := ast.Unparen(v).(type) {
		case *ast.Ident:
			if p.escapes(p.info.ObjectOf(v)) {
				return false
			}
		case *ast.SelectorExpr:
			// The variable that a field belongs to is looked at on its own.
			if sel := p.info.Selections[v]; sel == nil || sel.Indirect() {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// renames reports whether a variable that the fix declares at pos, for the code up to
// end, is in the way of another one of that name: the code at one of uses would not
// find it, or some code would find it in place of its own.
func (p *Package) renames(name string, pos, end token.Pos, uses []token.Pos) bool {
	between := func(obj types.Object) bool { return pos < obj.Pos() && obj.Pos() < end }
	for _, at := range uses {
		if obj := p.lookup(name, at); obj != nil && between(obj) {
			return true
		}
	}
	file, ok := p.root.FindByPos(pos, pos)
	if !ok {
		return false
	}
	body, ok := functionOf(file)
	if !ok {
		return false
	}
	for c := range body.Preorder((*ast.Ident)(nil)) {
		id := c.Node().(*ast.Ident)
		if id.Name != name || id.Pos() < pos || end <= id.Pos() {
			continue
		}
		// Fields, methods and labels have no scope of names.
		if obj := p.info.Uses[id]; obj != nil && obj.Parent() != nil && !between(obj) {
			return true
		}
	}
	return false
}

// lookup returns what a name means at a place.
func (p *Package) lookup(name string, at token.Pos) types.Object {
	for _, f := range p.files {
		if scope := p.info.Scopes[f]; scope != nil && f.FileStart <= at && at < f.FileEnd {
			if in := scope.Innermost(at); in != nil {
				_, obj := in.LookupParent(name, at)
				return obj
			}
		}
	}
	return nil
}
