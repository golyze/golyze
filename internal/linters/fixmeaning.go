package linters

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inline"
	"golang.org/x/tools/go/ast/astutil"
	"honnef.co/go/tools/quickfix/qf1005"
	"honnef.co/go/tools/quickfix/qf1006"
	"honnef.co/go/tools/simple/s1030"
)

// The findings of these rules are right, but in some code their fix does something
// else. They get a fix that keeps what the code does, or none.
func init() {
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
// parentheses there. So does the -b of `a-neg(b)`, since a--b does not compile. The inliner
// adds those that other places need, such as an operand of - and the x of x.f.
func (r rewrite) inParentheses() []analysis.SuggestedFix {
	return r.withText(func(e analysis.TextEdit) []byte {
		expr, err := parser.ParseExpr(string(e.NewText))
		if err != nil {
			return e.NewText // such as an import
		}
		path, _ := astutil.PathEnclosingInterval(r.file, e.Pos, e.End)
		for i, n := range path[:max(0, len(path)-1)] {
			if n.Pos() != e.Pos || n.End() != e.End {
				continue
			}
			needed := false
			switch outer := path[i+1].(type) {
			case *ast.UnaryExpr:
				needed = becomesOther(outer.Op, outer.OpPos, e)
			case *ast.BinaryExpr:
				needed = outer.Y == n && becomesOther(outer.Op, outer.OpPos, e)
				if inner, ok := expr.(*ast.BinaryExpr); ok {
					least := outer.Op.Precedence()
					if outer.Y == n && (inner.Op != outer.Op || !r.isAssociative(outer)) {
						least++
					}
					needed = needed || inner.Op.Precedence() < least
				}
			}
			if needed {
				return slices.Concat([]byte("("), e.NewText, []byte(")"))
			}
		}
		return e.NewText
	})
}

// becomesOther reports whether an operator and the text right after it start with another
// token, such as -- or the /* of a comment.
func becomesOther(op token.Token, pos token.Pos, e analysis.TextEdit) bool {
	if pos+token.Pos(len(op.String())) != e.Pos {
		return false
	}
	src := append([]byte(op.String()), e.NewText...)
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, nil, scanner.ScanComments)
	_, first, _ := s.Scan()
	return first != op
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
	if !ok {
		return r.d.SuggestedFixes
	}
	cond := ast.Unparen(branch.Cond)
	if !r.ordersFloats(cond) {
		return r.d.SuggestedFixes
	}
	var text bytes.Buffer
	if err := format.Node(&text, r.fset, cond); err != nil {
		return nil
	}
	return r.withText(func(e analysis.TextEdit) []byte {
		if len(e.NewText) == 0 {
			return nil
		}
		return slices.Concat([]byte(" !("), text.Bytes(), []byte(")"))
	})
}

// ordersFloats reports whether the negation of a condition would negate a comparison
// such as x < y of values that can be a NaN. That of !x is x, and that of an operand in
// parentheses is !(x).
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

func (r rewrite) isDoneWithBuffer() bool {
	conversion, ok := find[*ast.CallExpr](r.path)
	if !ok {
		return false
	}
	call, ok := ast.Unparen(conversion.Args[0]).(*ast.CallExpr)
	if !ok {
		return false
	}
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := ast.Unparen(method.X).(*ast.Ident)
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
