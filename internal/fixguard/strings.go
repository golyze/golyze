package fixguard

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
)

// stringsCut is about `i := strings.Index(s, sep)`, which becomes `before, after, ok :=
// strings.Cut(s, sep)`. The code can have one of these names already.
func stringsCut(f fix) string {
	_, cur, ok := enclosing[*ast.CallExpr](f.at)
	if !ok {
		return ""
	}
	var name *ast.Ident
	switch parent := cur.Parent().Node().(type) {
	case *ast.AssignStmt:
		name, _ = parent.Lhs[0].(*ast.Ident)
	case *ast.ValueSpec:
		name = parent.Names[0]
	}
	if name == nil || f.info.Defs[name] == nil {
		return "" // such as strings.Split(s, sep)[0], whose fix adds no name
	}
	scope := f.info.Defs[name].Parent()
	var names []string
	uses := map[string][]token.Pos{}
	for _, e := range f.edits {
		if e.Pos == name.Pos() {
			names = strings.Split(string(e.NewText), ", ")
		} else {
			used := strings.TrimPrefix(string(e.NewText), "!")
			uses[used] = append(uses[used], e.Pos)
		}
	}
	for _, n := range names {
		if n == "_" {
			continue
		}
		if f.renames(n, name.End(), scope.End(), uses[n]) {
			return "it declares the name " + n + ", which means something else there"
		}
		if old, ok := scope.Lookup(n).(*types.Var); ok && old.Pos() < name.Pos() && f.seenLater(cur, old) {
			return "it assigns to the variable " + n + " that is there already"
		}
	}
	return ""
}

// seenLater reports whether code that runs after c can see what a variable of the same
// scope holds without naming it after c: a return without results, a function literal,
// or whoever has its address.
func (p *Package) seenLater(c inspector.Cursor, v *types.Var) bool {
	if p.escapes(v) {
		return true
	}
	body, ok := functionOf(c)
	if !ok || v.Kind() != types.ResultVar {
		return false
	}
	for r := range body.Preorder((*ast.ReturnStmt)(nil)) {
		in, _ := functionOf(r)
		if in == body && r.Node().Pos() > c.Node().Pos() && len(r.Node().(*ast.ReturnStmt).Results) == 0 {
			return true
		}
	}
	return false
}

// stringsCutPrefix is about two shapes. In `if strings.HasPrefix(s, p) { ...
// strings.TrimPrefix(s, p) }`, the condition computes the rest too. In `if rest :=
// strings.TrimPrefix(s, p); rest != s`, it becomes whether s starts with p.
func stringsCutPrefix(f fix) string {
	stmt, cur, ok := enclosing[*ast.IfStmt](f.at)
	if !ok {
		return ""
	}
	if assign, ok := stmt.Init.(*ast.AssignStmt); ok {
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if ok && len(call.Args) == 2 && !f.notEmpty(call.Args[1]) {
			return "the condition would be true for an empty string to cut off"
		}
		return ""
	}
	cond, ok := stmt.Cond.(*ast.CallExpr)
	if !ok || len(stmt.Body.List) == 0 {
		return ""
	}
	first := cur.ChildAt(edge.IfStmt_Body, -1).ChildAt(edge.BlockStmt_List, 0)
	for c := range first.Preorder((*ast.CallExpr)(nil)) {
		trim := c.Node().(*ast.CallExpr)
		if _, ok := f.replaces(trim); !ok {
			continue
		}
		for i, arg := range cond.Args {
			if i < len(trim.Args) && !f.sameNames(arg, trim.Args[i]) {
				return "the two calls have different variables of the same name"
			}
			if f.changesBefore(c, first, arg) {
				return "the string can change between the condition and the place that cuts it"
			}
		}
	}
	return ""
}

// changesBefore reports whether an expression can have another value at c than it had
// when the statement around it started.
func (p *Package) changesBefore(c, stmt inspector.Cursor, e ast.Expr) bool {
	local := p.local(e)
	for a := range c.Enclosing() {
		switch a.ParentEdgeKind() {
		case edge.FuncLit_Body:
			// A variable that a function literal uses is not local.
			if !local {
				return true
			}
		case edge.ForStmt_Body, edge.ForStmt_Cond, edge.ForStmt_Post, edge.RangeStmt_Body:
			// It is evaluated again after the code behind it ran.
			if loop := a.Parent(); p.assignsTo(loop, e, token.NoPos) || !local && p.runsBefore(loop, token.NoPos) {
				return true
			}
		}
		if a == stmt {
			break
		}
	}
	return p.assignsTo(stmt, e, c.Node().Pos()) || !local && p.runsBefore(stmt, c.Node().Pos())
}

// assignsTo reports whether code below c assigns to a variable that an expression reads.
// With a position, it has to do so before that is evaluated.
func (p *Package) assignsTo(c inspector.Cursor, e ast.Expr, before token.Pos) bool {
	for _, x := range p.assigned(c, e) {
		if !before.IsValid() || x.Node().Pos() < before {
			// An assignment evaluates its right side first.
			if s, ok := x.Parent().Node().(*ast.AssignStmt); ok && s.TokPos < before && before < s.End() {
				continue
			}
			return true
		}
	}
	return false
}

// runsBefore reports whether code below c calls a function before a position, or at all
// when that is not valid.
func (p *Package) runsBefore(c inspector.Cursor, before token.Pos) bool {
	for x := range c.Preorder((*ast.CallExpr)(nil)) {
		call := x.Node().(*ast.CallExpr)
		if p.runs(call) && (!before.IsValid() || call.End() <= before) {
			return true
		}
	}
	return false
}

// notEmpty reports whether the code shows that a string is never empty.
func (p *Package) notEmpty(e ast.Expr) bool {
	e = ast.Unparen(e)
	if v := p.info.Types[e].Value; v != nil {
		return v.Kind() == constant.String && constant.StringVal(v) != ""
	}
	b, ok := e.(*ast.BinaryExpr)
	return ok && b.Op == token.ADD && (p.notEmpty(b.X) || p.notEmpty(b.Y))
}
