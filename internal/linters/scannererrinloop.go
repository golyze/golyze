package linters

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

const scannerErrDoc = `Report Scanner.Err checked only inside the Scan loop.
A line over 64 KiB or a read error ends the loop of a bufio.Scanner, and a check
of Err inside the loop can miss it, so the function goes on with part of the
data as if it had read it all. Check Err after the loop.

A loop is reported when its condition calls Scan, its body calls Err and Err is
not called on the scanner after it. A loop that never calls Err is not reported,
nor is a scanner that other code can check: one that is a parameter, a result or
a package variable, or in a field of one, that is used in another way than
through its methods, such as passed to a function, or that a variable got from
somewhere else than a call or a composite literal.

A loop on a struct that the function wraps the scanner in, with Err checked on
the scanner itself, and one that a goto leaves for an earlier check get a wrong
finding.`

func scannerErrInLoopCheck() *Check {
	a := &analysis.Analyzer{Name: "scannererrinloop", Doc: scannerErrDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runScannerErr}
	return &Check{Name: "scanner-err-in-loop", Analyzer: a, Doc: firstLine(scannerErrDoc), Local: true, IgnoresGoMod: true}
}

func runScannerErr(pass *analysis.Pass) (any, error) {
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	for cur := range root.Preorder((*ast.ForStmt)(nil)) {
		loop := cur.Node().(*ast.ForStmt)
		for _, scan := range scannedIn(pass.TypesInfo, loop.Cond) {
			path := selectedPath(pass.TypesInfo, scan)
			if path == nil || !callsErr(pass.TypesInfo, loop.Body, path) || handledElsewhere(pass.TypesInfo, cur, path) {
				continue
			}
			name := types.ExprString(scan.X)
			pass.Report(analysis.Diagnostic{
				Pos:     loop.Pos(),
				End:     loop.Cond.End(),
				Message: "check " + name + ".Err() after the loop: a check inside it can miss the error that ends the loop",
			})
			break
		}
	}
	return nil, nil
}

// scannedIn returns the selectors of the calls of Scan that keep a loop with
// this condition going. A negated call and one side of || are left out: the body
// can then run when Scan has failed, where Err is the right thing to call.
func scannedIn(info *types.Info, cond ast.Expr) []*ast.SelectorExpr {
	switch e := ast.Unparen(cond).(type) {
	case *ast.BinaryExpr:
		if e.Op == token.LAND {
			return append(scannedIn(info, e.X), scannedIn(info, e.Y)...)
		}
	case *ast.CallExpr:
		sel, ok := ast.Unparen(e.Fun).(*ast.SelectorExpr)
		if !ok {
			return nil
		}
		if s := info.Selections[sel]; s != nil && s.Kind() == types.MethodVal && s.Obj().(*types.Func).FullName() == "(*bufio.Scanner).Scan" {
			return []*ast.SelectorExpr{sel}
		}
	}
	return nil
}

// varPath names what e stands for: a variable, followed by the fields selected
// from it. It returns nil for anything else, such as the result of a call.
func varPath(info *types.Info, e ast.Expr) []types.Object {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		if v, ok := info.ObjectOf(e).(*types.Var); ok && !v.IsField() {
			return []types.Object{v}
		}
	case *ast.StarExpr:
		return varPath(info, e.X)
	case *ast.SelectorExpr:
		if info.Selections[e] == nil { // a variable of another package
			return varPath(info, e.Sel)
		}
		if info.Selections[e].Kind() == types.FieldVal {
			return selectedPath(info, e)
		}
	}
	return nil
}

// selectedPath names what a selector selects from: for a field, the field
// itself, and for a method, its receiver. Both include the embedded fields
// that the selector leaves out, so that s.Err and s.Scanner.Err agree.
func selectedPath(info *types.Info, e *ast.SelectorExpr) []types.Object {
	sel := info.Selections[e]
	if sel == nil {
		return nil
	}
	path := varPath(info, e.X)
	if path == nil {
		return nil
	}
	index := sel.Index()
	if sel.Kind() != types.FieldVal {
		index = index[:len(index)-1]
	}
	t := info.TypeOf(e.X)
	for _, i := range index {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		field := t.Underlying().(*types.Struct).Field(i)
		path, t = append(path, field.Origin()), field.Type()
	}
	return path
}

// errSelector returns c's selector if it is Err of the scanner at path.
func errSelector(info *types.Info, n ast.Node, path []types.Object) *ast.SelectorExpr {
	if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Err" && slices.Equal(selectedPath(info, sel), path) {
		return sel
	}
	return nil
}

func callsErr(info *types.Info, body *ast.BlockStmt, path []types.Object) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && errSelector(info, ast.Unparen(call.Fun), path) != nil {
			found = true
		}
		return !found
	})
	return found
}

// handledElsewhere reports whether Err of the scanner may be called once the
// loop has ended: by a call that can run then, or by other code that gets hold
// of the scanner. It looks at the whole declaration around the loop.
func handledElsewhere(info *types.Info, loop inspector.Cursor, path []types.Object) bool {
	// Any function of the package can check a package variable, and other packages too.
	if path[0].Parent() == path[0].Pkg().Scope() {
		return true
	}
	decl := loop
	for c := range loop.Enclosing((*ast.FuncDecl)(nil), (*ast.GenDecl)(nil)) {
		decl = c
	}
	for c := range decl.Preorder((*ast.Field)(nil), (*ast.CaseClause)(nil), (*ast.Ident)(nil), (*ast.SelectorExpr)(nil)) {
		if field, ok := c.Node().(*ast.Field); ok {
			// The caller holds a parameter or a result, and what is in it, and can
			// check it.
			if slices.ContainsFunc(field.Names, func(n *ast.Ident) bool { return info.Defs[n] == path[0] }) {
				return true
			}
			continue
		}
		if clause, ok := c.Node().(*ast.CaseClause); ok {
			// The variable of a type switch is the value that is switched on.
			if info.Implicits[clause] == path[0] {
				return true
			}
			continue
		}
		if errSelector(info, c.Node(), path) != nil {
			method := outerExpr(c)
			// A method value may be called at any time.
			if call, ok := method.Parent().Node().(*ast.CallExpr); !ok || call.Fun != method.Node() || canRunAfter(method, loop.Node()) {
				return true
			}
		}
		if sel, ok := c.Parent().Node().(*ast.SelectorExpr); ok && sel.Sel == c.Node() {
			continue
		}
		used := varPath(info, c.Node().(ast.Expr))
		if len(used) == 0 || len(used) > len(path) || !slices.Equal(used, path[:len(used)]) {
			continue
		}
		use := outerExpr(c)
		switch parent := use.Parent().Node().(type) {
		case *ast.BinaryExpr: // a comparison with nil
		case *ast.SelectorExpr:
			// A field, or a method of the scanner. Another method of what holds the
			// scanner can check it.
			if s := info.Selections[parent]; s != nil && s.Kind() != types.FieldVal && !slices.Equal(selectedPath(info, parent), path) {
				return true
			}
		case *ast.AssignStmt:
			i := slices.Index(parent.Lhs, use.Node().(ast.Expr))
			if i < 0 || isShared(info, parent.Rhs, i) {
				return true
			}
		case *ast.ValueSpec:
			i := slices.IndexFunc(parent.Names, func(n *ast.Ident) bool { return n == use.Node() })
			if i < 0 || isShared(info, parent.Values, i) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// outerExpr climbs from an expression over the parentheses and stars around it.
func outerExpr(c inspector.Cursor) inspector.Cursor {
	for {
		switch c.Parent().Node().(type) {
		case *ast.ParenExpr, *ast.StarExpr:
			c = c.Parent()
		default:
			return c
		}
	}
}

// isShared reports whether the i-th variable that values are assigned to gets a
// scanner that something else may hold too. Only a new one is not: the result
// of a call, a composite literal or nil.
func isShared(info *types.Info, values []ast.Expr, i int) bool {
	if len(values) == 0 {
		return false
	}
	// One value for several variables is a call, or a form with a second bool.
	value := ast.Unparen(values[min(i, len(values)-1)])
	for {
		switch v := value.(type) {
		case *ast.StarExpr:
			value = ast.Unparen(v.X)
		case *ast.UnaryExpr:
			if v.Op != token.AND {
				return true
			}
			value = ast.Unparen(v.X)
		case *ast.CallExpr, *ast.CompositeLit:
			return false
		default:
			return !info.Types[value].IsNil()
		}
	}
}

// canRunAfter reports whether the call at c can run after the loop: it follows
// the loop, a closure or defer holds it, or a loop around both comes back to it.
// A defer counts wherever it is, also in the body of the loop.
func canRunAfter(c inspector.Cursor, loop ast.Node) bool {
	at := c.Node()
	if at.Pos() >= loop.End() {
		return true
	}
	for outer := range c.Enclosing((*ast.FuncLit)(nil), (*ast.DeferStmt)(nil), (*ast.ForStmt)(nil), (*ast.RangeStmt)(nil)) {
		n := outer.Node()
		if _, ok := n.(*ast.DeferStmt); ok {
			return true
		}
		around := n.Pos() <= loop.Pos() && loop.End() <= n.End()
		// Inside the loop, only a defer outlives it.
		if at.Pos() >= loop.Pos() {
			continue
		}
		// A closure that does not hold the loop, or a loop that does.
		if _, closure := n.(*ast.FuncLit); closure != around {
			return true
		}
	}
	return false
}
