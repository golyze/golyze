// Package s1008 is a copy of honnef.co/go/tools/simple/s1008
// (MIT, see ../LICENSE); see ../README.md for the changes.
package s1008

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"strings"

	"github.com/golyze/golyze/internal/third_party/staticcheck/match"
	"honnef.co/go/tools/analysis/code"
	"honnef.co/go/tools/analysis/report"
	"honnef.co/go/tools/pattern"
	upstream "honnef.co/go/tools/simple/s1008"

	"golang.org/x/tools/go/analysis"
)

func init() { upstream.Analyzer.Run = run }

var (
	checkIfReturnQIf  = pattern.MustParse(`(IfStmt nil cond [(ReturnStmt [ret@(Builtin (Or "true" "false"))])] nil)`)
	checkIfReturnQRet = pattern.MustParse(`(ReturnStmt [ret@(Builtin (Or "true" "false"))])`)
)

func run(pass *analysis.Pass) (any, error) {
	// golyze: the comment map is built for a candidate's file only.
	var file *ast.File
	var cm ast.CommentMap
	fn := func(node ast.Node) {
		if f, ok := node.(*ast.File); ok {
			file, cm = f, nil
			return
		}

		block := node.(*ast.BlockStmt)
		l := len(block.List)
		if l < 2 {
			return
		}
		n1, n2 := block.List[l-2], block.List[l-1]

		if len(block.List) >= 3 {
			if _, ok := block.List[l-3].(*ast.IfStmt); ok {
				// Do not flag a series of if statements
				return
			}
		}
		// golyze: the shapes the two patterns require.
		if !ifReturnsBool(n1) || !returnsBool(n2) {
			return
		}
		m1, ok := code.Match(pass, checkIfReturnQIf, n1)
		if !ok {
			return
		}
		m2, ok := code.Match(pass, checkIfReturnQRet, n2)
		if !ok {
			return
		}

		if op, ok := m1.State["cond"].(*ast.BinaryExpr); ok {
			switch op.Op {
			case token.EQL, token.LSS, token.GTR, token.NEQ, token.LEQ, token.GEQ:
			default:
				return
			}
		}

		ret1 := m1.State["ret"].(*ast.Ident)
		ret2 := m2.State["ret"].(*ast.Ident)
		if ret1.Name == ret2.Name {
			// we want the function to return true and false, not the
			// same value both times.
			return
		}

		hasComments := func(n ast.Node) bool {
			if cm == nil {
				cm = ast.NewCommentMap(pass.Fset, file, file.Comments)
			}
			cmf := cm.Filter(n)
			for _, groups := range cmf {
				for _, group := range groups {
					for _, cmt := range group.List {
						if strings.HasPrefix(cmt.Text, "//@ diag") {
							// Staticcheck test cases use comments to mark
							// expected diagnostics. Ignore these comments so we
							// can test this check.
							continue
						}
						// golyze: the comment that suppresses the finding would take it
						// away, and golyze would ask to remove the comment as unused.
						if strings.HasPrefix(cmt.Text, "//golyze:ignore") {
							continue
						}
						return true
					}
				}
			}
			return false
		}

		// Don't flag if either branch is commented
		if hasComments(n1) || hasComments(n2) {
			return
		}

		cond := m1.State["cond"].(ast.Expr)
		origCond := cond
		if ret1.Name == "false" {
			cond = negate(pass, cond)
		}
		report.Report(pass, n1,
			fmt.Sprintf("should use 'return %s' instead of 'if %s { return %s }; return %s'",
				report.Render(pass, cond),
				report.Render(pass, origCond), report.Render(pass, ret1), report.Render(pass, ret2)),
			report.FilterGenerated())
	}
	code.Preorder(pass, fn, (*ast.File)(nil), (*ast.BlockStmt)(nil))
	return nil, nil
}

// golyze: ifReturnsBool and returnsBool accept every statement
// checkIfReturnQIf and checkIfReturnQRet can match.
func ifReturnsBool(n ast.Stmt) bool {
	s, ok := match.Unwrap(n).(*ast.IfStmt)
	return ok && s.Init == nil && s.Else == nil && len(s.Body.List) == 1 && returnsBool(s.Body.List[0])
}

func returnsBool(n ast.Stmt) bool {
	r, ok := match.Unwrap(n).(*ast.ReturnStmt)
	return ok && len(r.Results) == 1 && match.IsIdent(r.Results[0], "true", "false")
}

func negate(pass *analysis.Pass, expr ast.Expr) ast.Expr {
	switch expr := expr.(type) {
	case *ast.BinaryExpr:
		out := *expr
		switch expr.Op {
		case token.EQL:
			out.Op = token.NEQ
		case token.LSS:
			out.Op = token.GEQ
		case token.GTR:
			// Some builtins never return negative ints; "len(x) <= 0" should be "len(x) == 0".
			if call, ok := expr.X.(*ast.CallExpr); ok &&
				code.IsCallToAny(pass, call, "len", "cap", "copy") &&
				code.IsIntegerLiteral(pass, expr.Y, constant.MakeInt64(0)) {
				out.Op = token.EQL
			} else {
				out.Op = token.LEQ
			}
		case token.NEQ:
			out.Op = token.EQL
		case token.LEQ:
			out.Op = token.GTR
		case token.GEQ:
			out.Op = token.LSS
		}
		return &out
	case *ast.Ident, *ast.CallExpr, *ast.IndexExpr, *ast.StarExpr:
		return &ast.UnaryExpr{
			Op: token.NOT,
			X:  expr,
		}
	case *ast.UnaryExpr:
		if expr.Op == token.NOT {
			return expr.X
		}
		return &ast.UnaryExpr{
			Op: token.NOT,
			X:  expr,
		}
	default:
		return &ast.UnaryExpr{
			Op: token.NOT,
			X: &ast.ParenExpr{
				X: expr,
			},
		}
	}
}
