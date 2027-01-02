package fixguard

import (
	"go/ast"

	"golang.org/x/tools/go/ast/edge"
)

// minMax is about `x = a; if x > b { x = b }`, which becomes `x = min(a, b)`: b is
// evaluated before the assignment then.
func minMax(f fix) string {
	stmt, cur, ok := enclosing[*ast.IfStmt](f.at)
	if !ok || stmt.Else != nil || f.at.ParentEdgeKind() != edge.IfStmt_Cond {
		return ""
	}
	cond, ok := stmt.Cond.(*ast.BinaryExpr)
	if !ok {
		return ""
	}
	prev, ok := cur.PrevSibling()
	if !ok {
		return ""
	}
	before, ok := prev.Node().(*ast.AssignStmt)
	if !ok || len(before.Lhs) != 1 {
		return ""
	}
	x := before.Lhs[0]
	if f.calls(x) {
		return "it would call a function once that the code calls twice"
	}
	for _, operand := range []ast.Expr{cond.X, cond.Y} {
		// x itself stands for a.
		if !f.sameExpr(operand, x) && f.contains(operand, x) {
			return "the limit depends on the variable that is assigned, and the fix would compute it from the old value"
		}
	}
	return ""
}
