// Package qf1008 is a copy of honnef.co/go/tools/quickfix/qf1008 from v0.8.2
// (MIT, see ../LICENSE); see ../README.md for the changes.
package qf1008

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"honnef.co/go/tools/analysis/edit"
	"honnef.co/go/tools/analysis/report"
	upstream "honnef.co/go/tools/quickfix/qf1008"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

func init() { upstream.Analyzer.Run = run }

func run(pass *analysis.Pass) (any, error) {
	type Selector struct {
		Node   *ast.SelectorExpr
		X      ast.Expr
		Fields []*ast.Ident
	}

	// extractSelectors extracts uninterrupted sequences of selector expressions.
	// For example, for a.b.c().d.e[0].f.g three sequences will be returned: (X=a, X.b.c), (X=a.b.c(), X.d.e), and (X=a.b.c().d.e[0], X.f.g)
	//
	// It returns nil if the provided selector expression is not the root of a set of sequences.
	// For example, for a.b.c, if node is b.c, no selectors will be returned.
	//
	// golyze: upstream takes path from astutil.PathEnclosingInterval at
	// expr.Pos(), which walks the file from its root for each selector. That
	// path is every ancestor of expr, expr, and the nodes below expr that
	// start at expr.Pos(); upstream gives up when an ancestor is a selector.
	extractSelectors := func(cur inspector.Cursor) []Selector {
		expr := cur.Node().(*ast.SelectorExpr)
		for c := cur.Parent(); c.Node() != nil; c = c.Parent() {
			if _, ok := c.Node().(*ast.SelectorExpr); ok {
				// this expression is a subset of the entire chain, don't look at it.
				return nil
			}
		}
		var path []ast.Node
		for n := ast.Node(expr); n != nil; n = childAt(n, expr.Pos()) {
			path = append(path, n)
		}
		slices.Reverse(path)

		inChain := false
		var out []Selector
		for _, el := range path {
			if expr, ok := el.(*ast.SelectorExpr); ok {
				if !inChain {
					inChain = true
					out = append(out, Selector{X: expr.X})
				}
				sel := &out[len(out)-1]
				sel.Fields = append(sel.Fields, expr.Sel)
				sel.Node = expr
			} else if inChain {
				inChain = false
			}
		}
		return out
	}

	fn := func(cur inspector.Cursor) {
		expr := cur.Node().(*ast.SelectorExpr)

		if _, ok := expr.X.(*ast.SelectorExpr); !ok {
			// Avoid the expensive call to PathEnclosingInterval for the common 1-level deep selector, which cannot be shortened.
			return
		}

		sels := extractSelectors(cur)
		if len(sels) == 0 {
			return
		}

		for _, sel := range sels {
		fieldLoop:
			for base, fields := pass.TypesInfo.TypeOf(sel.X), sel.Fields; len(fields) >= 2; base, fields = pass.TypesInfo.ObjectOf(fields[0]).Type(), fields[1:] {
				hop1 := fields[0]
				hop2 := fields[1]

				// the selector expression might be a qualified identifier, which cannot be simplified
				if base == types.Typ[types.Invalid] {
					continue fieldLoop
				}

				// Check if we can skip a field in the chain of selectors.
				// We can skip a field 'b' if a.b.c and a.c resolve to the same object and take the same path.
				//
				// We set addressable to true unconditionally because we've already successfully type-checked the program,
				// which means either the selector doesn't need addressability, or it is addressable.
				leftObj, leftLeg, _ := types.LookupFieldOrMethod(base, true, pass.Pkg, hop1.Name)

				// We can't skip fields that aren't embedded
				if !leftObj.(*types.Var).Embedded() {
					continue fieldLoop
				}

				directObj, directPath, _ := types.LookupFieldOrMethod(base, true, pass.Pkg, hop2.Name)

				// Fail fast if omitting the embedded field leads to a different object
				if directObj != pass.TypesInfo.ObjectOf(hop2) {
					continue fieldLoop
				}

				_, rightLeg, _ := types.LookupFieldOrMethod(leftObj.Type(), true, pass.Pkg, hop2.Name)

				// Fail fast if the paths are obviously different
				if len(directPath) != len(leftLeg)+len(rightLeg) {
					continue fieldLoop
				}

				// Make sure that omitting the embedded field will take the same path to the final object.
				// Multiple paths involving different fields may lead to the same type-checker object, causing different runtime behavior.
				for i := range directPath {
					if i < len(leftLeg) {
						if leftLeg[i] != directPath[i] {
							continue fieldLoop
						}
					} else {
						if rightLeg[i-len(leftLeg)] != directPath[i] {
							continue fieldLoop
						}
					}
				}

				e := edit.Delete(edit.Range{hop1.Pos(), hop2.Pos()})
				report.Report(pass, hop1, fmt.Sprintf("could remove embedded field %q from selector", hop1.Name),
					report.Fixes(edit.Fix(fmt.Sprintf("Remove embedded field %q from selector", hop1.Name), e)))
			}
		}
	}
	for cur := range pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root().Preorder((*ast.SelectorExpr)(nil)) {
		fn(cur)
	}
	return nil, nil
}

// childAt is the child of n that starts at pos, which PathEnclosingInterval
// enters for an interval starting there; a token of n at pos, such as a
// parenthesis, has no node child at pos and ends the path.
func childAt(n ast.Node, pos token.Pos) ast.Node {
	var child ast.Node
	ast.Inspect(n, func(c ast.Node) bool {
		if c == n {
			return true
		}
		if child == nil && c != nil && c.Pos() == pos && c.End() > pos {
			child = c
		}
		return false
	})
	return child
}
