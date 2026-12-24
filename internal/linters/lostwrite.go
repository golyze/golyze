package linters

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/types/typeutil"
)

const lostWriteDoc = `Report a change to a copy of a struct that nothing reads.
A range value, a value receiver, a value parameter and a local variable with a
struct that was read from elsewhere are copies. A write to a field of one is
lost when nothing reads the variable afterwards. Store the copy back, as with
"subs[k] = s", or change the original through a pointer or an index.

The rule reports the last such write, also when it is a call of a function of
the package that only writes through the pointer it gets.

It does not report a variable that a closure, defer or go statement uses, nor
one whose address is taken otherwise, nor a named result, nor a variable that
only ever holds a composite literal or a zero value. It skips a function with a
label named _.`

func lostWriteCheck() *Check {
	a := &analysis.Analyzer{Name: "lostwrite", Doc: lostWriteDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runLostWrite}
	return &Check{Name: "lost-write", Analyzer: a, Doc: firstLine(lostWriteDoc), IgnoresGoMod: true}
}

// useKind is what a mention of a variable does with its value.
type useKind int

const (
	useRead   useKind = iota
	useAssign         // gives the whole variable a new value
	useWrite          // writes a field, or calls a function that only writes
	useEscape         // takes the address where the rule cannot follow it
)

type use struct {
	kind useKind
	// expr is what is written and call the call that writes it, if one does.
	expr ast.Expr
	call *ast.CallExpr
}

// structCopy is a local variable of a struct type.
type structCopy struct {
	owner ast.Node // the function that declares it
	// copied: it has held a value that exists elsewhere too.
	copied bool
	// skip: a use of it is not followed, or it is a result.
	skip   bool
	writes int
	uses   map[*ast.Ident]use
}

type lostWrites struct {
	pass  *analysis.Pass
	decls map[*types.Func]*ast.FuncDecl
	root  inspector.Cursor
	// writeOnly holds, for a parameter, whether its function only writes
	// through it. A parameter being decided is false, which ends a recursion.
	writeOnly map[*types.Var]bool
}

func runLostWrite(pass *analysis.Pass) (any, error) {
	l := &lostWrites{
		pass:      pass,
		root:      pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root(),
		writeOnly: map[*types.Var]bool{},
	}
	vars := map[*types.Var]*structCopy{}
	var order []*types.Var
	// implicit are the variables that a type switch statement assigns.
	implicit := map[ast.Stmt][]*types.Var{}
	of := func(v *types.Var, at inspector.Cursor) *structCopy {
		c := vars[v]
		if c == nil {
			owner, ok := declaring(at, v)
			if !ok {
				return nil
			}
			c = &structCopy{owner: owner, uses: map[*ast.Ident]use{}}
			vars[v] = c
			order = append(order, v)
		}
		return c
	}
	for cur := range l.root.Preorder((*ast.Ident)(nil), (*ast.TypeSwitchStmt)(nil)) {
		if s, ok := cur.Node().(*ast.TypeSwitchStmt); ok {
			for _, stmt := range s.Body.List {
				v, ok := pass.TypesInfo.Implicits[stmt].(*types.Var)
				if !ok || !isStruct(v.Type()) {
					continue
				}
				if c := of(v, cur); c != nil {
					c.copied = true
					implicit[s.Assign] = append(implicit[s.Assign], v)
				}
			}
			continue
		}
		id := cur.Node().(*ast.Ident)
		v, ok := pass.TypesInfo.ObjectOf(id).(*types.Var)
		if !ok || v.IsField() || v.Parent() == pass.Pkg.Scope() || !isStruct(v.Type()) {
			continue
		}
		c := of(v, cur)
		if c == nil {
			// A use in a signature without a body, or of another package.
			continue
		}
		if field, ok := cur.Parent().Node().(*ast.Field); ok && pass.TypesInfo.Defs[id] != nil {
			// The only names in a field list of a function are parameters.
			if isResult(cur.Parent(), field) {
				c.skip = true
			}
			c.copied = true
			continue
		}
		if spec, ok := cur.Parent().Node().(*ast.ValueSpec); ok && slices.Contains(spec.Names, id) {
			c.uses[id] = use{kind: useAssign}
			c.copied = c.copied || len(spec.Values) > 0 && !isLiteral(spec.Values, len(spec.Names), slices.Index(spec.Names, id))
			continue
		}
		if !within(cur, c.owner) {
			c.skip = true
			continue
		}
		u := l.classify(cur, false)
		switch u.kind {
		case useEscape:
			c.skip = true
		case useWrite:
			c.writes++
		case useAssign:
			switch p := cur.Parent().Node().(type) {
			case *ast.AssignStmt:
				c.copied = c.copied || !isLiteral(p.Rhs, len(p.Lhs), slices.Index(p.Lhs, ast.Expr(id)))
			case *ast.RangeStmt:
				c.copied = true
			}
		}
		c.uses[id] = u
	}

	// The variables of a function are followed over its graph together.
	owned := map[ast.Node][]*types.Var{}
	var owners []ast.Node
	for _, v := range order {
		c := vars[v]
		if c.skip || !c.copied || c.writes == 0 {
			continue
		}
		if owned[c.owner] == nil {
			owners = append(owners, c.owner)
		}
		owned[c.owner] = append(owned[c.owner], v)
	}
	for _, owner := range owners {
		if hasBlankLabel(body(owner)) {
			continue
		}
		uses := map[*ast.Ident]*types.Var{}
		for _, v := range owned[owner] {
			for id := range vars[v].uses {
				uses[id] = v
			}
		}
		g := cfg.New(body(owner), func(*ast.CallExpr) bool { return true })
		all := events(g, vars, uses, implicit)
		preds := make([][]int32, len(g.Blocks))
		for _, b := range g.Blocks {
			for _, s := range b.Succs {
				preds[s.Index] = append(preds[s.Index], b.Index)
			}
		}
		for _, v := range owned[owner] {
			l.report(v, g, preds, all[v])
		}
	}
	return nil, nil
}

// hasBlankLabel reports whether a label is "_". The graph takes all of them in
// a function for one place.
func hasBlankLabel(root ast.Node) bool {
	found := false
	ast.Inspect(root, func(n ast.Node) bool {
		if l, ok := n.(*ast.LabeledStmt); ok && l.Label.Name == "_" {
			found = true
		}
		return !found
	})
	return found
}

// declaring returns the innermost function around at that declares v.
func declaring(at inspector.Cursor, v *types.Var) (ast.Node, bool) {
	for f := range at.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
		if n := f.Node(); n.Pos() <= v.Pos() && v.Pos() < n.End() {
			return n, body(n) != nil
		}
	}
	return nil, false
}

// within reports whether a use runs as part of owner itself, not later or
// elsewhere as in a closure, defer or go statement.
func within(at inspector.Cursor, owner ast.Node) bool {
	for f := range at.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil), (*ast.DeferStmt)(nil), (*ast.GoStmt)(nil)) {
		return f.Node() == owner
	}
	return false
}

func body(f ast.Node) *ast.BlockStmt {
	switch f := f.(type) {
	case *ast.FuncDecl:
		return f.Body
	case *ast.FuncLit:
		return f.Body
	}
	return nil
}

func isResult(at inspector.Cursor, field *ast.Field) bool {
	for f := range at.Enclosing((*ast.FuncType)(nil)) {
		results := f.Node().(*ast.FuncType).Results
		return results != nil && slices.Contains(results.List, field)
	}
	return false
}

func isStruct(t types.Type) bool {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return false
	}
	_, ok := t.Underlying().(*types.Struct)
	return ok
}

// isLiteral reports whether the i-th of n variables gets a composite literal.
func isLiteral(values []ast.Expr, n, i int) bool {
	if len(values) != n || i < 0 {
		return false
	}
	_, ok := ast.Unparen(values[i]).(*ast.CompositeLit)
	return ok
}

// classify says what the mention of a variable at cur does with it. pointer
// says that the variable is a pointer to the struct rather than the struct.
func (l *lostWrites) classify(cur inspector.Cursor, pointer bool) use {
	info := l.pass.TypesInfo
	root := cur.Node().(*ast.Ident)
	// at is the part of the variable that the expression so far names.
	at, atRoot := cur, true
climb:
	for {
		e := at.Node().(ast.Expr)
		switch p := at.Parent().Node().(type) {
		case *ast.ParenExpr:
		case *ast.StarExpr:
			if !pointer || !atRoot {
				break climb
			}
			pointer = false
		case *ast.SelectorExpr:
			sel := info.Selections[p]
			if sel == nil || p.X != e {
				break climb
			}
			leaves, final := throughPointer(sel, pointer && atRoot)
			if leaves {
				return use{kind: useRead}
			}
			if sel.Kind() == types.MethodVal {
				recv := sel.Obj().(*types.Func).Signature().Recv().Type()
				if _, ok := recv.Underlying().(*types.Pointer); !ok || final {
					return use{kind: useRead}
				}
				call, ok := at.Parent().Parent().Node().(*ast.CallExpr)
				if !ok || call.Fun != ast.Expr(p) {
					return use{kind: useEscape}
				}
				return l.passed(call, -1)
			}
			pointer, atRoot = false, false
		case *ast.IndexExpr:
			if p.X != e || !isArray(info.TypeOf(e)) {
				break climb
			}
			atRoot = false
		case *ast.SliceExpr:
			if p.X == e && isArray(info.TypeOf(e)) {
				return use{kind: useEscape}
			}
			break climb
		case *ast.UnaryExpr:
			if p.Op != token.AND {
				break climb
			}
			// The address of the pointer lets a call point it elsewhere.
			if pointer && atRoot {
				return use{kind: useEscape}
			}
			arg := at.Parent()
			for {
				if _, ok := arg.Parent().Node().(*ast.ParenExpr); !ok {
					break
				}
				arg = arg.Parent()
			}
			if call, ok := arg.Parent().Node().(*ast.CallExpr); ok {
				if i := slices.Index(call.Args, arg.Node().(ast.Expr)); i >= 0 {
					return l.passed(call, i)
				}
			}
			return use{kind: useEscape}
		default:
			break climb
		}
		at = at.Parent()
	}

	e := at.Node().(ast.Expr)
	whole := ast.Unparen(e) == ast.Expr(root)
	switch p := at.Parent().Node().(type) {
	case *ast.AssignStmt:
		if slices.Contains(p.Lhs, e) {
			if whole {
				return use{kind: useAssign}
			}
			return use{kind: useWrite, expr: e}
		}
	case *ast.IncDecStmt:
		return use{kind: useWrite, expr: e}
	case *ast.RangeStmt:
		if p.Key == e || p.Value == e {
			if whole {
				return use{kind: useAssign}
			}
			return use{kind: useWrite, expr: e}
		}
	case *ast.CallExpr:
		if i := slices.Index(p.Args, e); i >= 0 && pointer && whole {
			return l.passed(p, i)
		}
	}
	return use{kind: useRead}
}

// throughPointer reports whether a selection follows a pointer, which leaves
// the copy, and whether what it selects a method on is a pointer itself. first
// allows the one pointer that the selection starts at.
func throughPointer(sel *types.Selection, first bool) (leaves, pointer bool) {
	t := sel.Recv()
	path := sel.Index()
	if sel.Kind() == types.MethodVal {
		path = path[:len(path)-1]
	}
	if p, ok := t.Underlying().(*types.Pointer); ok {
		if !first {
			return true, true
		}
		t = p.Elem()
	}
	for i, field := range path {
		s, ok := t.Underlying().(*types.Struct)
		if !ok {
			return true, false
		}
		t = s.Field(field).Type()
		if _, ok := t.Underlying().(*types.Pointer); ok {
			if i < len(path)-1 {
				return true, false
			}
			return false, sel.Kind() == types.MethodVal
		}
	}
	return false, false
}

func isArray(t types.Type) bool {
	if t == nil {
		return false
	}
	_, ok := t.Underlying().(*types.Array)
	return ok
}

// passed says what a call does with an address that it gets as argument i, or
// as receiver for -1. It is a write if the function is one of the package that
// only writes through it.
func (l *lostWrites) passed(call *ast.CallExpr, i int) use {
	escape := use{kind: useEscape}
	fn, ok := typeutil.Callee(l.pass.TypesInfo, call).(*types.Func)
	if !ok || fn.Pkg() != l.pass.Pkg {
		return escape
	}
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok {
		if s := l.pass.TypesInfo.Selections[sel]; s != nil && s.Kind() != types.MethodVal {
			return escape
		}
	}
	decl := l.decl(fn.Origin())
	if decl == nil {
		return escape
	}
	sig := l.pass.TypesInfo.Defs[decl.Name].(*types.Func).Signature()
	var param *types.Var
	switch {
	case i < 0:
		param = sig.Recv()
	case i < sig.Params().Len() && (!sig.Variadic() || i != sig.Params().Len()-1):
		param = sig.Params().At(i)
	}
	if param == nil || !l.onlyWrites(decl, param) {
		return escape
	}
	return use{kind: useWrite, expr: call.Fun, call: call}
}

func (l *lostWrites) decl(fn *types.Func) *ast.FuncDecl {
	if l.decls == nil {
		l.decls = map[*types.Func]*ast.FuncDecl{}
		for _, f := range l.pass.Files {
			for _, d := range f.Decls {
				if d, ok := d.(*ast.FuncDecl); ok && d.Body != nil {
					if fn, ok := l.pass.TypesInfo.Defs[d.Name].(*types.Func); ok {
						l.decls[fn] = d
					}
				}
			}
		}
	}
	return l.decls[fn]
}

// onlyWrites reports whether a function does nothing with a pointer parameter
// but write through it.
func (l *lostWrites) onlyWrites(decl *ast.FuncDecl, param *types.Var) bool {
	if known, ok := l.writeOnly[param]; ok {
		return known
	}
	l.writeOnly[param] = false
	if _, ok := param.Type().Underlying().(*types.Pointer); !ok {
		return false
	}
	writes := 0
	at, ok := l.root.FindNode(decl)
	if !ok {
		return false
	}
	for cur := range at.Preorder((*ast.Ident)(nil)) {
		if l.pass.TypesInfo.Uses[cur.Node().(*ast.Ident)] != types.Object(param) {
			continue
		}
		if !within(cur, decl) || l.classify(cur, true).kind != useWrite {
			return false
		}
		writes++
	}
	l.writeOnly[param] = writes > 0
	return writes > 0
}

// event is one use of a variable in a block, in the order they run.
type event struct {
	use
	at token.Pos
}

// events returns, for each variable, what the nodes of each block do with it.
func events(g *cfg.CFG, vars map[*types.Var]*structCopy, uses map[*ast.Ident]*types.Var,
	implicit map[ast.Stmt][]*types.Var,
) map[*types.Var]map[int32][]event {
	out := map[*types.Var]map[int32][]event{}
	add := func(v *types.Var, block int32, e ...event) {
		if out[v] == nil {
			out[v] = map[int32][]event{}
		}
		out[v][block] = append(out[v][block], e...)
	}
	// run adds what the uses under a node do. What it reads and calls runs
	// before what it assigns, which is left out where assigns is false.
	run := func(block int32, n ast.Node, assigns bool) {
		first, last := map[*types.Var][]event{}, map[*types.Var][]event{}
		var seen []*types.Var
		note := func(v *types.Var) {
			if first[v] == nil && last[v] == nil {
				seen = append(seen, v)
			}
		}
		ast.Inspect(n, func(m ast.Node) bool {
			id, ok := m.(*ast.Ident)
			if !ok || uses[id] == nil {
				return true
			}
			v := uses[id]
			u := vars[v].uses[id]
			note(v)
			switch {
			case u.call != nil:
				first[v] = append(first[v], event{u, u.call.End()})
			case u.kind == useRead:
				first[v] = append(first[v], event{u, id.Pos()})
			default:
				last[v] = append(last[v], event{u, id.Pos()})
			}
			return true
		})
		if s, ok := n.(ast.Stmt); ok {
			for _, v := range implicit[s] {
				note(v)
				last[v] = append(last[v], event{use: use{kind: useAssign}})
			}
		}
		for _, v := range seen {
			order(first[v])
			add(v, block, first[v]...)
			if assigns {
				add(v, block, last[v]...)
			}
		}
	}
	// comms are the statements of select cases. The graph runs all of them
	// before the cases, but only the chosen one assigns.
	comms := map[ast.Node]bool{}
	for _, b := range g.Blocks {
		if c, ok := b.Stmt.(*ast.CommClause); ok && c.Comm != nil {
			comms[c.Comm] = true
		}
	}
	for _, b := range g.Blocks {
		nodes := b.Nodes
		switch s := b.Stmt.(type) {
		// The graph has the key and value of a range before the loop, but each
		// iteration assigns them, and there may be none.
		case *ast.RangeStmt:
			if b.Kind == cfg.KindRangeBody {
				for _, e := range []ast.Expr{s.Key, s.Value} {
					if e != nil {
						run(b.Index, e, true)
					}
				}
			}
		case *ast.CommClause:
			if a, ok := s.Comm.(*ast.AssignStmt); ok && b.Kind == cfg.KindSelectCaseBody {
				for _, e := range a.Lhs {
					run(b.Index, e, true)
				}
				// The graph has the first of them here too.
				nodes = nodes[1:]
			}
		}
		for _, n := range nodes {
			// The key or value of a range, before the loop.
			if e, ok := n.(ast.Expr); ok {
				if id, ok := ast.Unparen(e).(*ast.Ident); ok && uses[id] != nil && vars[uses[id]].uses[id].kind == useAssign {
					continue
				}
			}
			run(b.Index, n, !comms[n])
		}
	}
	return out
}

// order puts the reads and calls of a node in the order they can run in. Go
// does not say whether a variable is read before or after a call beside it,
// so only the reads in the arguments of a call are known to be before it.
func order(events []event) {
	for i, r := range events {
		if r.kind != useRead {
			continue
		}
		for _, c := range events {
			if c.call != nil && (r.at < c.call.Lparen || r.at > c.call.Rparen) {
				events[i].at = math.MaxInt
			}
		}
	}
	slices.SortStableFunc(events, func(a, b event) int { return cmp.Compare(a.at, b.at) })
}

// ahead is what can happen to a variable before it is assigned again.
type ahead struct {
	read bool
	// write is the position of the write that comes last in the source.
	write token.Pos
}

func (a ahead) before(e event) ahead {
	switch e.kind {
	case useRead:
		a.read = true
	case useAssign:
		return ahead{}
	case useWrite:
		a.write = max(a.write, e.expr.Pos())
	}
	return a
}

// report reports the writes to v that no read follows, and of those only the
// ones that no write further down in the source follows.
func (l *lostWrites) report(v *types.Var, g *cfg.CFG, preds [][]int32, events map[int32][]event) {
	// in is what is ahead at the start of each block. It only grows, and only
	// the blocks that lead to a use have any.
	in := map[int32]ahead{}
	out := func(b int32) (a ahead) {
		for _, s := range g.Blocks[b].Succs {
			a.read = a.read || in[s.Index].read
			a.write = max(a.write, in[s.Index].write)
		}
		return a
	}
	todo := slices.Sorted(maps.Keys(events))
	for len(todo) > 0 {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		a := out(b)
		for _, e := range slices.Backward(events[b]) {
			a = a.before(e)
		}
		if a != in[b] {
			in[b] = a
			todo = append(todo, preds[b]...)
		}
	}
	for _, b := range slices.Sorted(maps.Keys(events)) {
		if !g.Blocks[b].Live {
			continue
		}
		a := out(b)
		for _, e := range slices.Backward(events[b]) {
			if e.kind == useWrite && !a.read && a.write <= e.expr.Pos() {
				l.lost(v, e)
			}
			a = a.before(e)
		}
	}
}

func (l *lostWrites) lost(v *types.Var, e event) {
	// An index can be any expression, also a string literal of several lines.
	what := types.ExprString(e.expr)
	if strings.ContainsFunc(what, func(r rune) bool { return !unicode.IsPrint(r) }) {
		what = v.Name()
	}
	pos, end := e.expr.Pos(), e.expr.End()
	change := "the change to " + what + " is lost"
	if e.call != nil {
		change, pos, end = "what "+what+" writes to it is lost", e.call.Pos(), e.call.End()
	}
	l.pass.Report(analysis.Diagnostic{Pos: pos, End: end,
		Message: v.Name() + " is a copy that nothing reads after this, so " + change})
}
