package linters

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const nilWrapDoc = `Report wrapping an error that is known to be nil.
The statements before the call show that the error is nil, as after
"if err != nil { return }". fmt.Errorf with one %w then puts %!w(<nil>) in the
text, and Wrap, WithMessage and Annotate of an errors package return nil, so the
failure looks like success. Wrap the error that holds the failure, or make a new
error without wrapping.

The rule takes every such function of an errors package to return nil for nil,
as that of github.com/pkg/errors does.

A literal nil is not reported, nor are errors.Trace and errors.WithStack, which
are used to return success, nor test files, nor functions with a second error
parameter, as Wrap(err, replacement) of github.com/juju/errors. The rule does
not follow an error that a closure assigns or whose address is taken, nor, in a
closure, one declared outside it, and it skips functions with goto.`

func nilWrapCheck() *Check {
	a := &analysis.Analyzer{Name: "nilwrap", Doc: nilWrapDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runNilWrap}
	return &Check{Name: "nil-wrap", Analyzer: a, Doc: firstLine(nilWrapDoc), Local: true, IgnoresGoMod: true}
}

func runNilWrap(pass *analysis.Pass) (any, error) {
	// Few functions wrap a variable at all, so only those are followed.
	var functions []ast.Node
	seen := map[ast.Node]bool{}
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	for call := range root.Preorder((*ast.CallExpr)(nil)) {
		if _, ok := wrapping(pass.TypesInfo, call.Node().(*ast.CallExpr)); !ok {
			continue
		}
		var outermost ast.Node
		for f := range call.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
			outermost = f.Node()
		}
		if outermost != nil && !seen[outermost] {
			seen[outermost] = true
			functions = append(functions, outermost)
		}
	}
	for _, f := range functions {
		if strings.HasSuffix(pass.Fset.PositionFor(f.Pos(), false).Filename, "_test.go") || hasGoto(f) {
			continue
		}
		w := &nilFlow{pass: pass, unknown: assignedElsewhere(pass.TypesInfo, f)}
		switch f := f.(type) {
		case *ast.FuncDecl:
			w.function(f.Pos(), f.Type, f.Body)
		case *ast.FuncLit:
			w.function(f.Pos(), f.Type, f.Body)
		}
	}
	return nil, nil
}

// wrapped is a call that wraps the error in a variable.
type wrapped struct {
	err  *ast.Ident
	name string // of the function, as "errors.Wrap"
	// errorf: the call is fmt.Errorf, which returns an error also for nil.
	errorf bool
}

func wrapping(info *types.Info, call *ast.CallExpr) (wrapped, bool) {
	var name string
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		name = f.Name
	case *ast.SelectorExpr:
		name = f.Sel.Name
	}
	wrapper := strings.HasPrefix(name, "Wrap") || strings.HasPrefix(name, "WithMessage") || strings.HasPrefix(name, "Annotate")
	if !wrapper && name != "Errorf" || call.Ellipsis.IsValid() {
		return wrapped{}, false
	}
	fn, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Signature().Recv() != nil {
		return wrapped{}, false
	}
	out := wrapped{name: fn.Pkg().Name() + "." + fn.Name()}
	var arg ast.Expr
	switch {
	case fn.Pkg().Path() == "fmt" && fn.Name() == "Errorf":
		arg, out.errorf = errorfOperand(info, call), true
	case wrapper && strings.HasSuffix(fn.Pkg().Path(), "/errors"):
		arg = wrapperOperand(fn.Signature(), call)
	}
	if arg == nil {
		return wrapped{}, false
	}
	// A nil pointer in an error is not a nil error, so only interfaces count.
	id, ok := ast.Unparen(arg).(*ast.Ident)
	if !ok || !isErrorInterface(info.TypeOf(id)) {
		return wrapped{}, false
	}
	out.err = id
	return out, true
}

// errorfOperand returns the only error argument of a fmt.Errorf whose format
// has one %w that takes it, or nil.
func errorfOperand(info *types.Info, call *ast.CallExpr) ast.Expr {
	if len(call.Args) < 2 {
		return nil
	}
	format := info.Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String {
		return nil
	}
	wrapped := wrapOperands(constant.StringVal(format))
	if len(wrapped) != 1 {
		return nil
	}
	var out ast.Expr
	for i, a := range call.Args[1:] {
		if t := info.TypeOf(a); t != nil && types.Implements(t, errorInterface) {
			if out != nil || i != wrapped[0] {
				return nil
			}
			out = a
		}
	}
	return out
}

// wrapOperands returns, for each %w of a format, which argument after the
// format it takes. A * of a width or precision takes one too, and [n] jumps.
func wrapOperands(format string) []int {
	var out []int
	arg := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		for i++; i < len(format); i++ {
			switch c := format[i]; {
			case strings.IndexByte("+-# .0123456789", c) >= 0:
				continue
			case c == '*':
				arg++
				continue
			case c == '[':
				number, _, ok := strings.Cut(format[i+1:], "]")
				n, err := strconv.Atoi(number)
				if !ok || err != nil {
					return nil
				}
				arg, i = n-1, i+len(number)+1
				continue
			case c == 'w':
				out = append(out, arg)
				arg++
			case c != '%':
				arg++
			}
			break
		}
	}
	return out
}

// wrapperOperand returns the argument for the only parameter of type error of a
// function that returns an error, or nil. With a second one, as in Wrap(err,
// replacement) of github.com/juju/errors, the result need not be nil.
func wrapperOperand(sig *types.Signature, call *ast.CallExpr) ast.Expr {
	if sig.Results().Len() != 1 || !types.Implements(sig.Results().At(0).Type(), errorInterface) {
		return nil
	}
	params := sig.Params()
	var out ast.Expr
	errorParams := 0
	for i := range params.Len() {
		if types.Identical(params.At(i).Type(), errorType) {
			if errorParams++; i < len(call.Args) {
				out = call.Args[i]
			}
		}
	}
	if errorParams != 1 {
		return nil
	}
	return out
}

// isErrorInterface leaves out type parameters: a type argument can be a struct,
// whose zero value is no nil error.
func isErrorInterface(t types.Type) bool {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return false
	}
	return t != nil && types.IsInterface(t) && types.Implements(t, errorInterface)
}

func hasGoto(root ast.Node) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if b, ok := n.(*ast.BranchStmt); ok && b.Tok == token.GOTO {
			found = true
		}
		return !found
	})
	return found
}

// assigned calls f for each variable that a statement under root gives a value.
func assigned(info *types.Info, root ast.Node, f func(*types.Var)) {
	ident := func(e ast.Expr) {
		if id, ok := ast.Unparen(e).(*ast.Ident); ok {
			if v, ok := info.ObjectOf(id).(*types.Var); ok {
				f(v)
			}
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				ident(l)
			}
		case *ast.RangeStmt:
			if n.Key != nil {
				ident(n.Key)
			}
			if n.Value != nil {
				ident(n.Value)
			}
		}
		return true
	})
}

// assignedElsewhere returns the variables of a function whose value can change
// where its statements do not show it: those that a closure assigns and those
// whose address is taken.
func assignedElsewhere(info *types.Info, root ast.Node) map[*types.Var]bool {
	out := map[*types.Var]bool{}
	ast.Inspect(root, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			assigned(info, n.Body, func(v *types.Var) {
				if v.Pos() < n.Pos() || v.Pos() >= n.End() {
					out[v] = true
				}
			})
		case *ast.UnaryExpr:
			if id, ok := ast.Unparen(n.X).(*ast.Ident); ok && n.Op == token.AND {
				if v, ok := info.Uses[id].(*types.Var); ok {
					out[v] = true
				}
			}
		}
		return true
	})
	return out
}

// nilVars are the variables that are nil whenever the code at a place runs. A
// nil map is a place that does not run; an empty one knows nothing.
type nilVars map[*types.Var]bool

func (s nilVars) with(v *types.Var, isNil bool) nilVars {
	if s == nil || v == nil || s[v] == isNil {
		return s
	}
	out := maps.Clone(s)
	if isNil {
		out[v] = true
	} else {
		delete(out, v)
	}
	return out
}

// join is what holds where two paths meet.
func join(a, b nilVars) nilVars {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	}
	out := nilVars{}
	for v := range a {
		if b[v] {
			out[v] = true
		}
	}
	return out
}

// nilFlow follows the statement lists of a function and reports the wrapping
// calls whose error is nil on every path to them. It follows only the variables
// of the function or closure that it is in: what a closure reads from around it
// can change while it runs, as in the body of a loop over a function iterator.
type nilFlow struct {
	pass    *analysis.Pass
	unknown map[*types.Var]bool
	targets []*breakTarget
	// from and to are the ends of the function or closure that is followed.
	from, to token.Pos
}

// breakTarget is a statement that a break can leave.
type breakTarget struct {
	label  string
	states nilVars // at all breaks so far
}

// local returns the variable that e names, if it is one whose nilness is
// followed.
func (w *nilFlow) local(e ast.Expr) *types.Var {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok {
		return nil
	}
	v, ok := w.pass.TypesInfo.ObjectOf(id).(*types.Var)
	if !ok || w.unknown[v] || v.Pos() < w.from || v.Pos() >= w.to || !isErrorInterface(v.Type()) {
		return nil
	}
	return v
}

func (w *nilFlow) isNil(e ast.Expr) bool { return w.pass.TypesInfo.Types[e].IsNil() }

// function follows a body on its own: a closure may run at any time, so it
// takes nothing from around it. Its named results start as nil. from is where
// its parameters and variables start.
func (w *nilFlow) function(from token.Pos, typ *ast.FuncType, body *ast.BlockStmt) {
	if body == nil {
		return
	}
	outerFrom, outerTo := w.from, w.to
	w.from, w.to = from, body.End()
	s := nilVars{}
	if typ.Results != nil {
		for _, f := range typ.Results.List {
			for _, name := range f.Names {
				if v := w.local(name); v != nil {
					s[v] = true
				}
			}
		}
	}
	targets := w.targets
	w.targets = nil
	w.list(body.List, s)
	w.targets, w.from, w.to = targets, outerFrom, outerTo
}

// expr reports in an expression that runs where s holds.
func (w *nilFlow) expr(e ast.Node, s nilVars) {
	if s == nil || e == nil {
		return
	}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			w.function(n.Pos(), n.Type, n.Body)
			return false
		case *ast.BinaryExpr:
			if n.Op == token.LAND || n.Op == token.LOR {
				w.cond(n, s)
				return false
			}
		case *ast.CallExpr:
			w.call(n, s)
		}
		return true
	})
}

func (w *nilFlow) call(call *ast.CallExpr, s nilVars) {
	c, ok := wrapping(w.pass.TypesInfo, call)
	if !ok || !s[w.local(c.err)] {
		return
	}
	if c.errorf {
		w.pass.Reportf(call.Pos(), "%s is nil here, so the text of this error will contain %%!w(<nil>)", c.err.Name)
		return
	}
	w.pass.Report(analysis.Diagnostic{Pos: call.Pos(), End: call.End(),
		Message: fmt.Sprintf("%s is nil here, so %s returns nil and the failure is lost", c.err.Name, c.name)})
}

// cond returns what holds where the condition is true and where it is false.
func (w *nilFlow) cond(e ast.Expr, s nilVars) (yes, no nilVars) {
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			yes, no = w.cond(e.X, s)
			return no, yes
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.LAND:
			xYes, xNo := w.cond(e.X, s)
			yes, no = w.cond(e.Y, xYes)
			return yes, join(xNo, no)
		case token.LOR:
			xYes, xNo := w.cond(e.X, s)
			yes, no = w.cond(e.Y, xNo)
			return join(xYes, yes), no
		case token.EQL, token.NEQ:
			x := e.X
			if w.isNil(x) {
				x = e.Y
			} else if !w.isNil(e.Y) {
				break
			}
			if v := w.local(x); v != nil && s != nil {
				yes, no = s.with(v, true), s.with(v, false)
				if e.Op == token.NEQ {
					return no, yes
				}
				return yes, no
			}
		}
	}
	w.expr(e, s)
	return s, s
}

func (w *nilFlow) list(list []ast.Stmt, s nilVars) nilVars {
	for _, stmt := range list {
		s = w.stmt(stmt, s, "")
	}
	return s
}

// stmt returns what holds after a statement that runs where s holds. label is
// that of the statement.
func (w *nilFlow) stmt(stmt ast.Stmt, s nilVars, label string) nilVars {
	if s == nil || stmt == nil {
		return s
	}
	switch n := stmt.(type) {
	case *ast.BlockStmt:
		return w.list(n.List, s)
	case *ast.LabeledStmt:
		return w.stmt(n.Stmt, s, n.Label.Name)
	case *ast.ExprStmt:
		w.expr(n.X, s)
		if call, ok := ast.Unparen(n.X).(*ast.CallExpr); ok && noReturn(w.pass.TypesInfo, call) {
			return nil
		}
	case *ast.AssignStmt:
		return w.assign(n.Lhs, n.Rhs, s)
	case *ast.DeclStmt:
		d, ok := n.Decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			return s
		}
		for _, spec := range d.Specs {
			v := spec.(*ast.ValueSpec)
			lhs := make([]ast.Expr, len(v.Names))
			for i, name := range v.Names {
				lhs[i] = name
			}
			if v.Values == nil {
				for _, l := range lhs {
					s = s.with(w.local(l), true)
				}
			} else {
				s = w.assign(lhs, v.Values, s)
			}
		}
	case *ast.IfStmt:
		yes, no := w.cond(n.Cond, w.stmt(n.Init, s, ""))
		if n.Else != nil {
			no = w.stmt(n.Else, no, "")
		}
		return join(w.stmt(n.Body, yes, ""), no)
	case *ast.ReturnStmt:
		w.expr(n, s)
		return nil
	case *ast.BranchStmt:
		switch n.Tok {
		case token.FALLTHROUGH:
			return s
		case token.BREAK:
			for _, t := range slices.Backward(w.targets) {
				if n.Label == nil || n.Label.Name == t.label {
					t.states = join(t.states, s)
					break
				}
			}
		}
		return nil
	case *ast.ForStmt:
		return w.loop(n, w.stmt(n.Init, s, ""), label)
	case *ast.RangeStmt:
		w.expr(n.X, s)
		again := w.afterAssignments(n, s)
		breaks := w.breakable(label, func() { w.stmt(n.Body, again, "") })
		return join(again, breaks)
	case *ast.SwitchStmt:
		return w.switched(n, w.stmt(n.Init, s, ""), label)
	case *ast.TypeSwitchStmt:
		return w.typeSwitched(n, w.stmt(n.Init, s, ""), label)
	case *ast.SelectStmt:
		var out nilVars
		breaks := w.breakable(label, func() {
			for _, c := range n.Body.List {
				c := c.(*ast.CommClause)
				out = join(out, w.list(c.Body, w.stmt(c.Comm, s, "")))
			}
		})
		return join(out, breaks)
	default:
		w.expr(n, s)
	}
	return s
}

// breakable runs f for a statement that a break can leave, and returns what
// holds at its breaks, nil without one.
func (w *nilFlow) breakable(label string, f func()) nilVars {
	t := &breakTarget{label: label}
	w.targets = append(w.targets, t)
	f()
	w.targets = w.targets[:len(w.targets)-1]
	return t.states
}

// afterAssignments drops what a loop assigns, which holds in no iteration but
// perhaps the first.
func (w *nilFlow) afterAssignments(loop ast.Node, s nilVars) nilVars {
	if s == nil {
		return nil
	}
	out := maps.Clone(s)
	assigned(w.pass.TypesInfo, loop, func(v *types.Var) { delete(out, v) })
	return out
}

func (w *nilFlow) loop(n *ast.ForStmt, s nilVars, label string) nilVars {
	again := w.afterAssignments(n, s)
	yes, no := again, nilVars(nil) // without a condition, only a break leaves
	if n.Cond != nil {
		yes, no = w.cond(n.Cond, again)
	}
	breaks := w.breakable(label, func() {
		w.stmt(n.Body, yes, "")
		w.stmt(n.Post, again, "")
	})
	return join(no, breaks)
}

func (w *nilFlow) assign(lhs, rhs []ast.Expr, s nilVars) nilVars {
	for _, r := range rhs {
		w.expr(r, s)
	}
	// The right side has the values from before, as in `a, b = b, a`.
	isNil := make([]bool, len(lhs))
	if len(lhs) == len(rhs) {
		for i, r := range rhs {
			isNil[i] = w.isNil(r) || s[w.local(r)]
		}
	}
	for i, l := range lhs {
		if _, ok := ast.Unparen(l).(*ast.Ident); !ok {
			w.expr(l, s)
		}
		s = s.with(w.local(l), isNil[i])
	}
	return s
}

func (w *nilFlow) switched(n *ast.SwitchStmt, s nilVars, label string) nilVars {
	if s == nil {
		return nil
	}
	w.expr(n.Tag, s)
	// rest is what holds where no case before matched.
	rest := s
	entry := map[*ast.CaseClause]nilVars{}
	for _, c := range clauses(n.Body) {
		if c.List == nil {
			entry[c] = rest
		}
		for _, e := range c.List {
			yes, no := rest, rest
			switch {
			case n.Tag == nil:
				yes, no = w.cond(e, rest)
			case w.isNil(e):
				v := w.local(n.Tag)
				yes, no = rest.with(v, true), rest.with(v, false)
			default:
				w.expr(e, rest)
			}
			entry[c], rest = join(entry[c], yes), no
		}
	}
	var out, fallen nilVars
	hasDefault := false
	breaks := w.breakable(label, func() {
		// In source order, which fallthrough goes by.
		for _, stmt := range n.Body.List {
			c := stmt.(*ast.CaseClause)
			hasDefault = hasDefault || c.List == nil
			end := w.list(c.Body, join(entry[c], fallen))
			fallen = nil
			if last := len(c.Body) - 1; last >= 0 && isFallthrough(c.Body[last]) {
				fallen = end
			} else {
				out = join(out, end)
			}
		}
	})
	if !hasDefault {
		out = join(out, rest)
	}
	return join(out, breaks)
}

func isFallthrough(s ast.Stmt) bool {
	b, ok := s.(*ast.BranchStmt)
	return ok && b.Tok == token.FALLTHROUGH
}

func (w *nilFlow) typeSwitched(n *ast.TypeSwitchStmt, s nilVars, label string) nilVars {
	if s == nil {
		return nil
	}
	var x ast.Expr
	switch a := n.Assign.(type) {
	case *ast.ExprStmt:
		x = ast.Unparen(a.X).(*ast.TypeAssertExpr).X
	case *ast.AssignStmt:
		x = ast.Unparen(a.Rhs[0]).(*ast.TypeAssertExpr).X
	}
	w.expr(x, s)
	v := w.local(x)
	var out nilVars
	hasDefault := false
	breaks := w.breakable(label, func() {
		for _, stmt := range n.Body.List {
			c := stmt.(*ast.CaseClause)
			entry := s
			switch {
			case c.List == nil:
				hasDefault = true
			case len(c.List) == 1 && w.isNil(c.List[0]):
				entry = s.with(v, true)
				if o, ok := w.pass.TypesInfo.Implicits[c].(*types.Var); ok && !w.unknown[o] && isErrorInterface(o.Type()) {
					entry = entry.with(o, true)
				}
			default:
				entry = s.with(v, false)
			}
			out = join(out, w.list(c.Body, entry))
		}
	})
	if !hasDefault {
		out = join(out, s)
	}
	return join(out, breaks)
}

// noReturn reports whether a call does not return.
func noReturn(info *types.Info, call *ast.CallExpr) bool {
	switch f := typeutil.Callee(info, call).(type) {
	case *types.Builtin:
		return f.Name() == "panic"
	case *types.Func:
		if f.Pkg() == nil {
			return false
		}
		switch f.Pkg().Path() {
		case "os":
			return f.Name() == "Exit"
		case "runtime":
			return f.Name() == "Goexit"
		case "log":
			return strings.HasPrefix(f.Name(), "Fatal") || strings.HasPrefix(f.Name(), "Panic")
		}
	}
	return false
}
