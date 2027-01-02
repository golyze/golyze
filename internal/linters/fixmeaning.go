package linters

import (
	"bytes"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inline"
	"golang.org/x/tools/go/ast/astutil"
	"honnef.co/go/tools/quickfix/qf1005"
	"honnef.co/go/tools/quickfix/qf1006"
	"honnef.co/go/tools/simple/s1001"
	"honnef.co/go/tools/simple/s1030"
)

// In some code, the fixes of these rules do something else than the code. Where the
// finding is right all the same, it gets a fix that keeps what the code does, or none.
// Where the code shows that the finding is wrong, it is not reported.
func init() {
	for a, wrong := range map[*analysis.Analyzer]func(rewrite) bool{
		s1001.Analyzer: rewrite.copiesOverItself,
		s1030.Analyzer: rewrite.keepsBytes,
	} {
		run := a.Run
		a.Run = func(pass *analysis.Pass) (any, error) {
			p := *pass
			p.Report = func(d analysis.Diagnostic) {
				if r, ok := rewriteOf(pass, d); !ok || !wrong(r) {
					pass.Report(d)
				}
			}
			return run(&p)
		}
	}
	for a, change := range map[*analysis.Analyzer]func(rewrite) []analysis.SuggestedFix{
		inline.Analyzer: rewrite.inParentheses,
		qf1005.Analyzer: rewrite.inParentheses,
		qf1006.Analyzer: rewrite.withNaN,
		s1030.Analyzer:  rewrite.withOwnBytes,
	} {
		run := a.Run
		a.Run = func(pass *analysis.Pass) (any, error) {
			p := *pass
			p.Report = func(d analysis.Diagnostic) {
				if r, ok := rewriteOf(pass, d); ok {
					d.SuggestedFixes = change(r)
				}
				pass.Report(d)
			}
			return run(&p)
		}
	}
}

// withText returns the fixes with other texts for their edits.
func (r rewrite) withText(text func(analysis.TextEdit) []byte) []analysis.SuggestedFix {
	fixes := slices.Clone(r.d.SuggestedFixes)
	for i, fix := range fixes {
		fixes[i].TextEdits = slices.Clone(fix.TextEdits)
		for j, e := range fix.TextEdits {
			fixes[i].TextEdits[j].NewText = text(e)
		}
	}
	return fixes
}

// inParentheses: the sub(b, c) of `a - sub(b, c)` becomes `b - c`, and that needs
// parentheses there.
func (r rewrite) inParentheses() []analysis.SuggestedFix {
	return r.withText(func(e analysis.TextEdit) []byte {
		expr, err := parser.ParseExpr(string(e.NewText))
		if err != nil {
			return e.NewText // such as an import
		}
		inner, ok := expr.(*ast.BinaryExpr)
		if !ok {
			return e.NewText
		}
		path, _ := astutil.PathEnclosingInterval(r.file, e.Pos, e.End)
		for i, n := range path[:max(0, len(path)-1)] {
			outer, ok := path[i+1].(*ast.BinaryExpr)
			if !ok || n.Pos() != e.Pos || n.End() != e.End {
				continue
			}
			least := outer.Op.Precedence()
			if outer.Y == n && (inner.Op != outer.Op || !r.isAssociative(outer)) {
				least++
			}
			if inner.Op.Precedence() < least {
				return slices.Concat([]byte("("), e.NewText, []byte(")"))
			}
		}
		return e.NewText
	})
}

// isAssociative reports whether a op (b op c) is the same as a op b op c.
func (r rewrite) isAssociative(e *ast.BinaryExpr) bool {
	switch e.Op {
	case token.LAND, token.LOR:
		return true
	case token.ADD, token.MUL, token.AND, token.OR, token.XOR:
		t, ok := r.info.TypeOf(e).Underlying().(*types.Basic)
		return ok && t.Info()&(types.IsInteger|types.IsString) != 0
	}
	return false
}

// withNaN: `if d < 0.01 { break }` goes on for a NaN, and a loop `for d >= 0.01` ends.
func (r rewrite) withNaN() []analysis.SuggestedFix {
	branch, ok := find[*ast.IfStmt](r.path)
	if !ok || !r.ordersFloats(branch.Cond) {
		return r.d.SuggestedFixes
	}
	return r.withText(func(e analysis.TextEdit) []byte {
		if len(e.NewText) == 0 {
			return nil
		}
		return []byte(" !(" + types.ExprString(branch.Cond) + ")")
	})
}

// ordersFloats reports whether the negation of a condition would negate a comparison
// such as x < y of values that can be a NaN.
func (r rewrite) ordersFloats(e ast.Expr) bool {
	b, ok := e.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	switch b.Op {
	case token.LAND, token.LOR:
		return r.ordersFloats(b.X) || r.ordersFloats(b.Y)
	case token.LSS, token.GTR, token.LEQ, token.GEQ:
		t, ok := r.info.TypeOf(b.X).Underlying().(*types.Basic)
		return !ok || t.Info()&types.IsFloat != 0
	}
	return false
}

// withOwnBytes: what buf.Bytes() returns changes with the buffer, and []byte(buf.String())
// is a copy. Without a fix, unless the function has a buffer of its own and is done with it.
func (r rewrite) withOwnBytes() []analysis.SuggestedFix {
	if !bytes.HasSuffix(r.edits()[0].NewText, []byte(".Bytes()")) || r.isDoneWithBuffer() {
		return r.d.SuggestedFixes
	}
	return nil
}

// keepsBytes: in `saved := []byte(buf.String()); buf.Reset(); use(saved)`, saved has to be
// a copy.
func (r rewrite) keepsBytes() bool {
	if !bytes.HasSuffix(r.edits()[0].NewText, []byte(".Bytes()")) {
		return false
	}
	conversion, ok := find[*ast.CallExpr](r.path)
	if !ok {
		return false
	}
	buf := receiver(conversion.Args[0])
	if buf == nil {
		return false
	}
	// A call that has the bytes as an argument is done with them before the buffer changes.
	var kept types.Object
	switch parent := r.path[slices.Index(r.path, ast.Node(conversion))+1].(type) {
	case *ast.AssignStmt:
		if id, ok := parent.Lhs[0].(*ast.Ident); ok && len(parent.Lhs) == 1 {
			kept = r.info.Defs[id]
		}
	case *ast.CallExpr:
		if id, ok := parent.Fun.(*ast.Ident); !ok || id.Name != "append" || parent.Ellipsis.IsValid() {
			return false
		}
	case *ast.ReturnStmt, *ast.KeyValueExpr, *ast.CompositeLit:
	default:
		return false
	}
	function := r.path[max(0, len(r.path)-2)]
	return has(function, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return false
		}
		method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok || method.Sel.Name != "Reset" && method.Sel.Name != "Truncate" ||
			types.ExprString(method.X) != types.ExprString(buf) || !r.sameNames(method.X, buf) {
			return false
		}
		if kept != nil {
			return has(function, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				return ok && call.Pos() > conversion.End() && id.Pos() > call.End() && r.info.Uses[id] == kept
			})
		}
		return call.Pos() > conversion.End() || slices.ContainsFunc(r.path, func(around ast.Node) bool {
			return repeats(around) && around.Pos() <= call.Pos() && call.Pos() < around.End()
		}) || has(function, func(n ast.Node) bool {
			later, ok := n.(*ast.DeferStmt)
			return ok && later.Pos() <= call.Pos() && call.Pos() < later.End()
		})
	})
}

// copiesOverItself: a loop that copies buf[:6] to buf[2:8] reads what it has written, and
// copy does not.
func (r rewrite) copiesOverItself() bool {
	var body *ast.BlockStmt
	var from ast.Expr
	for _, n := range r.path {
		switch n := n.(type) {
		case *ast.RangeStmt:
			body, from = n.Body, n.X
		case *ast.ForStmt:
			body = n.Body
		default:
			continue
		}
		break
	}
	if body == nil {
		return false
	}
	assign, ok := body.List[0].(*ast.AssignStmt)
	if !ok {
		return false
	}
	to := assign.Lhs[0].(*ast.IndexExpr).X
	if x, ok := ast.Unparen(assign.Rhs[0]).(*ast.IndexExpr); ok && from == nil {
		from = x.X
	}
	if from == nil {
		return false
	}
	src, srcParts := r.sliced(from)
	dst, dstParts := r.sliced(to)
	if types.ExprString(src) != types.ExprString(dst) || !r.sameNames(src, dst) {
		return false
	}
	start, known := r.start(dstParts)
	if known && start == 0 {
		return false // it reads each element before it writes it
	}
	if other, ok := r.start(srcParts); ok && known && start <= other {
		return false
	}
	// buf[:n] and buf[n:] have nothing in common.
	return len(srcParts) != 1 || len(dstParts) != 1 || srcParts[0].High == nil ||
		types.ExprString(srcParts[0].High) != types.ExprString(dstParts[0].Low)
}

// sliced returns what an expression is a slice of, as far as the function shows it, and
// the slice expressions on the way there.
func (r rewrite) sliced(e ast.Expr) (ast.Expr, []*ast.SliceExpr) {
	var parts []*ast.SliceExpr
	for {
		e = ast.Unparen(e)
		if s, ok := e.(*ast.SliceExpr); ok {
			parts, e = append(parts, s), s.X
			continue
		}
		id, ok := e.(*ast.Ident)
		if !ok {
			return e, parts
		}
		value := r.onlyValue(r.info.Uses[id])
		if value == nil {
			return e, parts
		}
		e = value
	}
}

// onlyValue returns the slice expression that a variable is declared with, when nothing
// assigns to the variable again.
func (r rewrite) onlyValue(v types.Object) *ast.SliceExpr {
	var value *ast.SliceExpr
	again := has(r.path[max(0, len(r.path)-2)], func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return false
		}
		for i, lhs := range assign.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok || v == nil || r.info.ObjectOf(id) != v {
				continue
			}
			if r.info.Defs[id] == nil {
				return true
			}
			if len(assign.Lhs) == len(assign.Rhs) {
				value, _ = ast.Unparen(assign.Rhs[i]).(*ast.SliceExpr)
			}
		}
		return false
	})
	if again {
		return nil
	}
	return value
}

// start returns where slices of slices start, when constants tell.
func (r rewrite) start(parts []*ast.SliceExpr) (int64, bool) {
	sum := int64(0)
	for _, s := range parts {
		if s.Low == nil {
			continue
		}
		v := r.info.Types[s.Low].Value
		if v == nil {
			return 0, false
		}
		n, ok := constant.Int64Val(constant.ToInt(v))
		if !ok {
			return 0, false
		}
		sum += n
	}
	return sum, true
}

func (r rewrite) isDoneWithBuffer() bool {
	conversion, ok := find[*ast.CallExpr](r.path)
	if !ok {
		return false
	}
	id, ok := ast.Unparen(receiver(conversion.Args[0])).(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := r.info.Uses[id].(*types.Var)
	if !ok || v.Kind() != types.LocalVar {
		return false
	}
	for _, n := range r.path {
		if n.Pos() <= v.Pos() && v.Pos() < n.End() {
			break
		}
		if repeats(n) {
			return false
		}
	}
	function := r.path[max(0, len(r.path)-2)]
	return r.startsEmpty(function, v) && !has(function, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			return n.Pos() > conversion.End() && r.info.Uses[n] == v
		case *ast.DeferStmt, *ast.GoStmt:
			return n.Pos() > v.Pos() && r.uses(n, v)
		case *ast.FuncLit:
			return r.shares(n, v)
		case *ast.AssignStmt:
			// Another variable can have the buffer from then on.
			return slices.ContainsFunc(n.Rhs, func(e ast.Expr) bool { return r.isBuffer(e, v) })
		case *ast.KeyValueExpr:
			return r.isBuffer(n.Value, v)
		}
		return false
	})
}

// isBuffer reports whether an expression is a variable or its address.
func (r rewrite) isBuffer(e ast.Expr, v types.Object) bool {
	e = ast.Unparen(e)
	if u, ok := e.(*ast.UnaryExpr); ok && u.Op == token.AND {
		e = ast.Unparen(u.X)
	}
	id, ok := e.(*ast.Ident)
	return ok && r.info.Uses[id] == v
}

// startsEmpty reports whether a variable is a buffer, or is declared with a pointer to a
// new one.
func (r rewrite) startsEmpty(function ast.Node, v *types.Var) bool {
	if _, pointer := v.Type().Underlying().(*types.Pointer); !pointer {
		return true
	}
	return has(function, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || assign.Lhs[0].Pos() != v.Pos() {
			return false
		}
		switch e := ast.Unparen(assign.Rhs[0]).(type) {
		case *ast.UnaryExpr:
			_, ok := e.X.(*ast.CompositeLit)
			return ok
		case *ast.CallExpr:
			// Any other argument of NewBuffer is memory that someone else has too.
			return r.info.Types[e.Fun].IsBuiltin() || len(e.Args) == 1 && r.info.Types[e.Args[0]].IsNil()
		}
		return false
	})
}
