// Package match holds the syntactic tests the copied checks run before
// their pattern match.
package match

import (
	"go/ast"
	"iter"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/pattern"
)

// Matches is code.Matches for a pattern without root call symbols, which
// code.Matches tests against every node of its entry types; keep is
// tested first, and only the nodes it accepts are matched.
func Matches(pass *analysis.Pass, q pattern.Pattern, keep func(ast.Node) bool) iter.Seq2[ast.Node, *pattern.Matcher] {
	if len(q.RootCallSymbols) != 0 {
		panic("match.Matches: the pattern has root call symbols, which code.Matches looks up in the type index; use code.Matches")
	}
	return func(yield func(ast.Node, *pattern.Matcher) bool) {
		if !code.CouldMatchAny(pass, q) {
			return
		}
		ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
		ins.Nodes(q.EntryNodes, func(node ast.Node, push bool) bool {
			if !push || !keep(node) {
				return true
			}
			if m, ok := code.Match(pass, q, node); ok {
				return yield(node, m)
			}
			return true
		})
	}
}

// Unwrap strips the nodes the pattern matcher looks through on the
// concrete side (see match in honnef.co/go/tools/pattern).
func Unwrap(n ast.Node) ast.Node {
	for {
		switch x := n.(type) {
		case *ast.ParenExpr:
			n = x.X
		case *ast.ExprStmt:
			n = x.X
		case *ast.LabeledStmt:
			n = x.Stmt
		default:
			return n
		}
	}
}

// FunName is the name a pattern's (Symbol ...) can resolve for a call's
// function: the identifier, or the selector's name, under any parentheses
// and type arguments. It is empty for any other expression.
func FunName(e ast.Expr) string {
	for {
		switch x := Unwrap(e).(type) {
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return x.Sel.Name
		default:
			return ""
		}
	}
}

// CallTo reports whether e is a call whose function is named one of names.
func CallTo(e ast.Node, names ...string) bool {
	call, ok := Unwrap(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	name := FunName(call.Fun)
	for _, n := range names {
		if name == n {
			return true
		}
	}
	return false
}

// IsIdent reports whether e is an identifier named one of names.
func IsIdent(e ast.Node, names ...string) bool {
	id, ok := Unwrap(e).(*ast.Ident)
	if !ok {
		return false
	}
	for _, n := range names {
		if id.Name == n {
			return true
		}
	}
	return false
}
