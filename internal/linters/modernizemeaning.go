package linters

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/modernize"
	"golang.org/x/tools/go/ast/astutil"
)

// changesMeaning tells, by rule of modernize, the findings that propose code which
// does something else than the code there is. The rules propose them for every
// module and `--fix` applies them unseen, so these are not reported.
var changesMeaning = map[string]func(rewrite) bool{
	"embedlit":         rewrite.movesIntoLiteral,
	"errorsastype":     rewrite.forgetsLastError,
	"forvar":           rewrite.joinsVariables,
	"mapsloop":         rewrite.reordersCalls,
	"minmax":           rewrite.readsOldOperand,
	"newexpr":          rewrite.dropsCall,
	"rangeint":         rewrite.losesLastIndex,
	"stditerators":     rewrite.sharesElement,
	"stringscutprefix": rewrite.cutsOther,
}

func init() {
	for _, a := range modernize.Suite {
		run, changes := a.Run, changesMeaning[a.Name]
		if changes == nil && a != modernize.StringsCutAnalyzer {
			continue
		}
		a.Run = func(pass *analysis.Pass) (any, error) {
			p := *pass
			p.Report = func(d analysis.Diagnostic) {
				r, ok := rewriteOf(pass, d)
				switch {
				case ok && changes != nil && changes(r):
					return
				case ok && changes == nil && r.setsSeen():
					// Cut is right here, but not under the names of the fix.
					d.SuggestedFixes = nil
				}
				pass.Report(d)
			}
			return run(&p)
		}
	}
}

// rewrite is a finding of modernize, and the code that it is about.
type rewrite struct {
	info *types.Info
	pkg  *types.Package
	file *ast.File
	all  []*ast.File
	d    analysis.Diagnostic
	// path leads from the smallest node with all of the finding to the file.
	path []ast.Node
}

func rewriteOf(pass *analysis.Pass, d analysis.Diagnostic) (rewrite, bool) {
	i := slices.IndexFunc(pass.Files, func(f *ast.File) bool { return f.FileStart <= d.Pos && d.Pos < f.FileEnd })
	if i < 0 || len(d.SuggestedFixes) == 0 {
		return rewrite{}, false
	}
	path, _ := astutil.PathEnclosingInterval(pass.Files[i], d.Pos, d.End)
	return rewrite{pass.TypesInfo, pass.Pkg, pass.Files[i], pass.Files, d, path}, true
}

func (r rewrite) edits() []analysis.TextEdit { return r.d.SuggestedFixes[0].TextEdits }

// readsOldOperand: in `d = a; if d > n-d { d = n - d }`, the second operand is
// about the new d, which min(a, n-d) does not have yet. And a function max that is
// called with constants only gives a value of its type, where the built-in one
// gives a constant.
func (r rewrite) readsOldOperand() bool {
	if fn, ok := find[*ast.FuncDecl](r.path[:min(1, len(r.path))]); ok {
		return r.calledWithConstants(fn)
	}
	branch, ok := find[*ast.IfStmt](r.path)
	if !ok || branch.Else != nil {
		return false
	}
	assign, ok := branch.Body.List[0].(*ast.AssignStmt)
	return ok && reads(assign.Rhs[0], assign.Lhs[0])
}

func (r rewrite) calledWithConstants(fn *ast.FuncDecl) bool {
	obj := r.info.Defs[fn.Name]
	isConstant := func(e ast.Expr) bool { return r.info.Types[e].Value != nil }
	return slices.ContainsFunc(r.all, func(f *ast.File) bool {
		return has(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return false
			}
			id, ok := ast.Unparen(call.Fun).(*ast.Ident)
			if !ok || r.info.Uses[id] != obj || len(call.Args) == 0 || slices.ContainsFunc(call.Args, func(e ast.Expr) bool { return !isConstant(e) }) {
				return false
			}
			// A constant made of integers is an int too, unless its context has
			// another type, and then the call of the function would not compile.
			return !types.Identical(r.info.TypeOf(call), types.Typ[types.Int]) || slices.ContainsFunc(call.Args, func(e ast.Expr) bool { return !r.isIntConstant(e) })
		})
	})
}

// isIntConstant reports whether a constant without a context is an int.
func (r rewrite) isIntConstant(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.BasicLit:
		return e.Kind == token.INT
	case *ast.Ident:
		c, ok := r.info.Uses[e].(*types.Const)
		return ok && types.Identical(types.Default(c.Type()), types.Typ[types.Int])
	case *ast.UnaryExpr:
		return r.isIntConstant(e.X)
	}
	return false
}

// cutsOther: `if strings.HasPrefix(s, p) { for … { s = strings.TrimPrefix(s, p) } }`
// trims what is left of s each time, and the variable of CutPrefix does not change.
// And TrimPrefix leaves s as it is when the prefix is empty, for which CutPrefix
// says that it found it.
func (r rewrite) cutsOther() bool {
	branch, ok := find[*ast.IfStmt](r.path)
	if !ok {
		return false
	}
	if assign, ok := branch.Init.(*ast.AssignStmt); ok {
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		return ok && !r.isNotEmpty(call.Args[1])
	}
	for _, e := range r.edits() {
		if e.Pos < branch.Body.Pos() {
			continue
		}
		path, _ := astutil.PathEnclosingInterval(r.file, e.Pos, e.End)
		call, ok := find[*ast.CallExpr](path[:min(1, len(path))])
		if !ok {
			continue
		}
		first, again := branch.Body.List[0], false
		var own ast.Node // the statement with the call
		for _, n := range path {
			if n == ast.Node(branch.Body) {
				break
			}
			if _, ok := n.(ast.Stmt); ok && own == nil {
				own = n
			}
			again = again || repeats(n)
		}
		for _, arg := range call.Args {
			if has(first, func(n ast.Node) bool {
				return writes(n, arg) && (again || n.Pos() < call.Pos() && n != own)
			}) {
				return true
			}
		}
	}
	return false
}

// isNotEmpty reports whether a string or []byte is known to have something in it.
func (r rewrite) isNotEmpty(e ast.Expr) bool {
	if v := r.info.Types[e].Value; v != nil {
		return v.Kind() == constant.String && constant.StringVal(v) != ""
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.CallExpr:
		return r.info.Types[e.Fun].IsType() && len(e.Args) == 1 && r.isNotEmpty(e.Args[0])
	case *ast.CompositeLit:
		return len(e.Elts) > 0
	}
	return false
}

// setsSeen: in a function with the result ok, `before, _, ok := strings.Cut(…)` assigns
// to that result, which a return without values then returns. So it does for a variable
// that a deferred closure has.
func (r rewrite) setsSeen() bool {
	for _, e := range r.edits() {
		scope := r.pkg.Scope().Innermost(e.Pos)
		if scope == nil {
			continue
		}
		for name := range strings.SplitSeq(string(e.NewText), ", ") {
			v, ok := scope.Lookup(name).(*types.Var)
			if ok && (v.Kind() == types.ResultVar || has(r.file, func(n ast.Node) bool { return r.shares(n, v) })) {
				return true
			}
		}
	}
	return false
}

// reordersCalls: `for k, v := range load() { entries()[k] = v }` calls entries after load,
// for each key, and maps.Copy(entries(), load()) before it, once.
func (r rewrite) reordersCalls() bool {
	loop, ok := find[*ast.RangeStmt](r.path)
	if !ok {
		return false
	}
	_, isMap := r.info.TypeOf(loop.X).Underlying().(*types.Map)
	target := loop.Body.List[0].(*ast.AssignStmt).Lhs[0].(*ast.IndexExpr).X
	return r.calls(target) && (!isMap || r.calls(loop.X))
}

// dropsCall: `next().pointer(7)` calls next, and new(7) does not.
func (r rewrite) dropsCall() bool {
	call, ok := find[*ast.CallExpr](r.path)
	return ok && r.calls(call.Fun)
}

// movesIntoLiteral: in `cfg = config{}; cfg.Host = "a"; cfg.URL = url()`, url can read
// cfg.Host when cfg is a variable that others see.
func (r rewrite) movesIntoLiteral() bool {
	if len(r.path) < 2 {
		return false
	}
	assign, ok := r.path[1].(*ast.AssignStmt)
	if !ok || assign.Tok != token.ASSIGN {
		return false // what the statement declares is seen by what follows it only
	}
	id, ok := assign.Lhs[0].(*ast.Ident)
	if !ok {
		return false
	}
	v := r.info.Uses[id]
	if v == nil || v.Parent() != r.pkg.Scope() && !has(r.file, func(n ast.Node) bool { return r.shares(n, v) }) {
		return false
	}
	var last token.Pos
	for _, e := range r.edits() {
		last = max(last, e.Pos)
	}
	return has(r.file, func(n ast.Node) bool {
		return n.Pos() >= assign.End() && n.Pos() < last && r.isCall(n)
	})
}

// forgetsLastError: a variable that is declared before a loop still has the error of an
// earlier round where errors.As finds none, and that of AsType is new each time.
func (r rewrite) forgetsLastError() bool {
	branch, ok := find[*ast.IfStmt](r.path)
	if !ok {
		return false
	}
	call, ok := find[*ast.CallExpr](r.path)
	if !ok || len(call.Args) != 2 {
		return false
	}
	target, ok := call.Args[1].(*ast.UnaryExpr)
	if !ok {
		return false
	}
	id, ok := target.X.(*ast.Ident)
	if !ok {
		return false
	}
	v := r.info.Uses[id]
	again := false
	for _, n := range r.path[slices.Index(r.path, ast.Node(branch)):] {
		if n.Pos() <= v.Pos() && v.Pos() < n.End() {
			break
		}
		again = again || repeats(n)
	}
	without := branch.Else
	if _, negated := branch.Cond.(*ast.UnaryExpr); negated {
		without = branch.Body
	}
	return again && without != nil && r.uses(without, v)
}

// joinsVariables: after `name := name`, a later `name, err := clean(name)` in the body
// assigns to the copy, which a closure or pointer from before then sees. Without the
// copy it declares another variable.
func (r rewrite) joinsVariables() bool {
	loop, ok := find[*ast.RangeStmt](r.path)
	if !ok {
		return false
	}
	shared := map[types.Object]bool{}
	for _, stmt := range loop.Body.List {
		if assign, ok := stmt.(*ast.AssignStmt); ok && assign.Tok == token.DEFINE {
			for _, lhs := range assign.Lhs {
				id, ok := lhs.(*ast.Ident)
				if ok && shared[r.info.Uses[id]] {
					return true
				}
			}
		}
		if stmt.Pos() == r.d.Pos {
			continue
		}
		ast.Inspect(stmt, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if v := r.info.Uses[id]; v != nil && v.Parent() == r.info.Scopes[loop.Body] && r.declaredBy(v) && has(stmt, func(n ast.Node) bool { return r.shares(n, v) }) {
					shared[v] = true
				}
			}
			return true
		})
	}
	return false
}

// declaredBy reports whether the finding is about the declaration of v.
func (r rewrite) declaredBy(v types.Object) bool { return r.d.Pos <= v.Pos() && v.Pos() < r.d.End }

// losesLastIndex: after `for i = 0; i < n; i++`, i is n, and after `for i = range n` it
// is n-1. The rule looks for a use after the loop, and the next round of a loop around
// it can read i before it.
func (r rewrite) losesLastIndex() bool {
	loop, ok := find[*ast.ForStmt](r.path)
	if !ok {
		return false
	}
	init, ok := loop.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.ASSIGN {
		return false
	}
	id, ok := init.Lhs[0].(*ast.Ident)
	if !ok {
		return false
	}
	v := r.info.Uses[id]
	for _, n := range r.path[slices.Index(r.path, ast.Node(loop))+1:] {
		if n.Pos() <= v.Pos() && v.Pos() < n.End() {
			return false // each round has a variable of its own
		}
		if repeats(n) && has(n, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			return ok && r.info.Uses[id] == v && (id.Pos() < loop.Pos() || id.Pos() >= loop.End())
		}) {
			return true
		}
	}
	return false
}

// sharesElement: in `f := v.Field(i); f = f.Elem(); use(f, v.Field(i))`, the rule writes
// f for each v.Field(i), also where f is something else by then.
func (r rewrite) sharesElement() bool {
	var body *ast.BlockStmt
	for _, n := range r.path {
		switch n := n.(type) {
		case *ast.ForStmt:
			body = n.Body
		case *ast.RangeStmt:
			body = n.Body
		default:
			continue
		}
		break
	}
	if body == nil || len(body.List) == 0 {
		return false
	}
	first := body.List[0]
	if branch, ok := first.(*ast.IfStmt); ok && branch.Init != nil {
		first = branch.Init
	}
	assign, ok := first.(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 {
		return false
	}
	id, ok := assign.Lhs[0].(*ast.Ident)
	if !ok {
		return false
	}
	calls := 0
	for _, e := range r.edits() {
		if e.Pos >= body.Pos() && string(e.NewText) == id.Name {
			calls++
		}
	}
	return calls > 1 && has(body, func(n ast.Node) bool { return n != ast.Node(assign) && writes(n, id) })
}

// find returns the first node of a type.
func find[N ast.Node](path []ast.Node) (N, bool) {
	for _, n := range path {
		if n, ok := n.(N); ok {
			return n, true
		}
	}
	var none N
	return none, false
}

// has reports whether what is true for a node below root, or root itself.
func has(root ast.Node, what func(ast.Node) bool) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		found = found || n != nil && what(n)
		return !found
	})
	return found
}

// calls reports whether an expression calls a function.
func (r rewrite) calls(e ast.Expr) bool { return has(e, r.isCall) }

// isCall reports whether a node calls a function that is no conversion or built-in one.
func (r rewrite) isCall(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	return ok && !r.info.Types[call.Fun].IsType() && !r.info.Types[call.Fun].IsBuiltin()
}

// repeats reports whether what is in a node can run more than once for what is around it.
func repeats(n ast.Node) bool {
	switch n.(type) {
	case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit:
		return true
	}
	return false
}

// uses reports whether a variable is used in a node.
func (r rewrite) uses(root ast.Node, v types.Object) bool {
	return has(root, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		return ok && r.info.Uses[id] == v
	})
}

// shares reports whether a node is a closure with a variable from outside of it, or
// takes the address of the variable.
func (r rewrite) shares(n ast.Node, v types.Object) bool {
	switch n := n.(type) {
	case *ast.FuncLit:
		return (v.Pos() < n.Pos() || v.Pos() >= n.End()) && r.uses(n, v)
	case *ast.UnaryExpr:
		return n.Op == token.AND && r.uses(n.X, v)
	}
	return false
}

// reads reports whether an expression has another one in it, as it is written.
func reads(e, other ast.Expr) bool {
	text := types.ExprString(other)
	return has(e, func(n ast.Node) bool {
		x, ok := n.(ast.Expr)
		return ok && types.ExprString(x) == text
	})
}

// writes reports whether a node changes something that an expression reads, or takes
// its address.
func writes(n ast.Node, e ast.Expr) bool {
	var to []ast.Expr
	switch n := n.(type) {
	case *ast.AssignStmt:
		to = n.Lhs
	case *ast.IncDecStmt:
		to = []ast.Expr{n.X}
	case *ast.RangeStmt:
		if n.Tok == token.ASSIGN {
			to = []ast.Expr{n.Key, n.Value}
		}
	case *ast.UnaryExpr:
		if n.Op == token.AND {
			to = []ast.Expr{n.X}
		}
	}
	return slices.ContainsFunc(to, func(x ast.Expr) bool { return x != nil && reads(e, x) })
}
