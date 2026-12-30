package staticcheck

import (
	"go/ast"
	"go/token"
	"go/types"

	xtypeutil "golang.org/x/tools/go/types/typeutil"
	"honnef.co/go/tools/analysis/facts/purity"
	"honnef.co/go/tools/staticcheck/sa1023"
	"honnef.co/go/tools/staticcheck/sa1025"
	"honnef.co/go/tools/staticcheck/sa2003"
	"honnef.co/go/tools/staticcheck/sa4005"
	"honnef.co/go/tools/staticcheck/sa4008"
	"honnef.co/go/tools/staticcheck/sa4012"
	"honnef.co/go/tools/staticcheck/sa4017"
	"honnef.co/go/tools/staticcheck/sa5000"
	"honnef.co/go/tools/staticcheck/sa5005"
	"honnef.co/go/tools/staticcheck/sa5007"
	"honnef.co/go/tools/staticcheck/sa9008"

	"github.com/golyze/golyze/internal/third_party/staticcheck/buildir"
)

// These are the checks of golyze:recommended that read the IR, but for those that
// callcheck.Install tells about. A check that is not here has every function built, so a
// check that joins golyze:recommended should come here too (TestRecommendedNeeds).
func init() {
	buildir.Needs(purity.Lazy, func(f *buildir.Func) (bool, func(ast.Node) bool) {
		return purity.MayBePure(f.Obj), nil
	})
	buildir.Needs(sa1023.Analyzer, func(f *buildir.Func) (bool, func(ast.Node) bool) {
		return f.Obj.Name() == "Write" && f.Obj.Signature().Recv() != nil, nil
	})
	buildir.NeedsCallers(sa1025.Analyzer, "(*time.Timer).Reset")
	buildir.Needs(sa2003.Analyzer, defersLock)
	buildir.Needs(sa4005.Analyzer, setsField)
	buildir.Needs(sa4008.Analyzer, func(f *buildir.Func) (bool, func(ast.Node) bool) {
		return false, func(n ast.Node) bool {
			loop, ok := n.(*ast.ForStmt)
			return ok && mayNotCount(f, loop)
		}
	})
	buildir.NeedsCallers(sa4012.Analyzer, "math.NaN")
	buildir.Needs(sa4017.Analyzer, dropsResult)
	buildir.Needs(sa5000.Analyzer, setsNilMap)
	buildir.NeedsCallers(sa5005.Analyzer, "runtime.SetFinalizer")
	buildir.Needs(sa5007.Analyzer, func(f *buildir.Func) (bool, func(ast.Node) bool) {
		return false, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			return ok && id.Name == f.Obj.Name() && f.Info.Uses[id] == f.Obj
		}
	})
	buildir.Needs(sa9008.Analyzer, func(*buildir.Func) (bool, func(ast.Node) bool) {
		return false, func(n ast.Node) bool {
			s, ok := n.(*ast.IfStmt)
			if !ok || s.Else == nil {
				return false
			}
			init, ok := s.Init.(*ast.AssignStmt)
			if !ok || len(init.Rhs) != 1 {
				return false
			}
			_, ok = ast.Unparen(init.Rhs[0]).(*ast.TypeAssertExpr)
			return ok
		}
	})
}

// defersLock is of SA2003, which looks for a deferred call of Lock or RLock.
func defersLock(*buildir.Func) (bool, func(ast.Node) bool) {
	return false, func(n ast.Node) bool {
		d, ok := n.(*ast.DeferStmt)
		if !ok {
			return false
		}
		switch fun := ast.Unparen(d.Call.Fun).(type) {
		case *ast.SelectorExpr:
			return fun.Sel.Name == "Lock" || fun.Sel.Name == "RLock"
		case *ast.FuncLit:
			return false
		}
		return true
	}
}

// setsField is of SA4005, which looks for assignments to the fields of a receiver that is
// a struct, not a pointer.
func setsField(f *buildir.Func) (bool, func(ast.Node) bool) {
	recv := f.Obj.Signature().Recv()
	if recv == nil {
		return false, nil
	}
	if _, ok := recv.Type().Underlying().(*types.Struct); !ok {
		return false, nil
	}
	return false, eachSet(func(e ast.Expr) bool {
		_, ok := e.(*ast.SelectorExpr)
		return ok
	})
}

// eachSet calls f for each expression that a node assigns to.
func eachSet(f func(ast.Expr) bool) func(ast.Node) bool {
	return func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				if f(ast.Unparen(l)) {
					return true
				}
			}
		case *ast.IncDecStmt:
			return f(ast.Unparen(n.X))
		case *ast.RangeStmt:
			return n.Key != nil && f(ast.Unparen(n.Key)) || n.Value != nil && f(ast.Unparen(n.Value))
		}
		return false
	}
}

// mayNotCount is of SA4008, which looks at loops with a variable that is set, compared
// and counted up. What the comparison reads changes when the loop goes on after its body,
// and then the check has nothing to report.
func mayNotCount(f *buildir.Func, loop *ast.ForStmt) bool {
	init, ok := loop.Init.(*ast.AssignStmt)
	if !ok || len(init.Lhs) != 1 {
		return false
	}
	cond, ok := loop.Cond.(*ast.BinaryExpr)
	if !ok {
		return false
	}
	x, ok := cond.X.(*ast.Ident)
	if !ok {
		return false
	}
	post, ok := loop.Post.(*ast.IncDecStmt)
	if !ok {
		return false
	}
	counts, ok := ast.Unparen(post.X).(*ast.Ident)
	return !ok || f.Info.ObjectOf(counts) != f.Info.ObjectOf(x) || mayLeave(f, loop.Body.List)
}

// mayLeave reports whether the end of some statements may be out of reach.
func mayLeave(f *buildir.Func, stmts []ast.Stmt) bool {
	for _, s := range stmts {
		switch s := s.(type) {
		case *ast.AssignStmt, *ast.IncDecStmt, *ast.DeclStmt, *ast.EmptyStmt, *ast.SendStmt, *ast.DeferStmt, *ast.GoStmt, *ast.RangeStmt:
		case *ast.ExprStmt:
			call, ok := ast.Unparen(s.X).(*ast.CallExpr)
			if !ok {
				continue // it receives from a channel
			}
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && id.Name == "panic" {
				return true
			}
			if fn := xtypeutil.StaticCallee(f.Info, call); fn != nil && f.CFGs.NoReturn(fn) {
				return true
			}
		case *ast.BlockStmt:
			if mayLeave(f, s.List) {
				return true
			}
		case *ast.IfStmt:
			if s.Else != nil && mayLeave(f, s.Body.List) && mayLeave(f, []ast.Stmt{s.Else}) {
				return true
			}
		case *ast.ForStmt:
			if s.Cond == nil {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// setsNilMap is of SA5000, which looks for an assignment to an element of a map that is
// known to be nil: a variable that starts so, or a nil that is written as one.
func setsNilMap(f *buildir.Func) (bool, func(ast.Node) bool) {
	isMap := func(e ast.Expr) bool {
		t := f.Info.TypeOf(e)
		if t == nil {
			return false
		}
		_, ok := t.Underlying().(*types.Map)
		return ok
	}
	sets, isNil := false, false
	set := eachSet(func(e ast.Expr) bool {
		i, ok := e.(*ast.IndexExpr)
		if !ok || !isMap(i.X) {
			return false
		}
		switch x := ast.Unparen(i.X).(type) {
		case *ast.Ident:
			sets = true
		case *ast.SelectorExpr, *ast.IndexExpr:
			// It is read from memory, which the IR knows nothing of.
		case *ast.CallExpr:
			return f.Info.Types[x.Fun].IsType()
		default:
			return true
		}
		return false
	})
	return false, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil:
			return sets && isNil
		case *ast.Ident:
			if _, ok := f.Info.Uses[n].(*types.Nil); ok && isMap(n) {
				isNil = true
			}
		case *ast.ValueSpec:
			if len(n.Values) == 0 && isMap(n.Type) {
				isNil = true
			}
		case *ast.FuncType:
			if n.Results != nil {
				for _, r := range n.Results.List {
					if len(r.Names) > 0 && isMap(r.Type) {
						isNil = true
					}
				}
			}
		}
		return set(n)
	}
}

// dropsResult is of SA4017, which looks for calls of pure functions whose result nothing
// in the IR refers to: one that is a statement or is assigned to _, but also one that is
// assigned to a variable that is not read before it is set again. A variable counts as
// read when it is set once and appears anywhere but where the IR may not refer to it. So
// one that is only read in code that is never reached is missed.
func dropsResult(f *buildir.Func) (bool, func(ast.Node) bool) {
	if !hasPureCall(f) {
		return false, nil
	}
	type assigned struct {
		to *types.Var
	}
	var (
		found    bool
		values   bool // a function that may be pure is used other than in a call
		dynamic  bool // the result of a call of a value is dropped
		called   = map[*ast.Ident]bool{}
		sets     = map[*types.Var]int{}
		reads    = map[*types.Var]int{}
		assigns  []assigned
		mayBeOne = func(call *ast.CallExpr) bool {
			fn := xtypeutil.StaticCallee(f.Info, call)
			if fn == nil {
				_, isBuiltin := f.Info.Uses[calledName(call)].(*types.Builtin)
				_, isLit := ast.Unparen(call.Fun).(*ast.FuncLit)
				dynamic = dynamic || !isBuiltin && !isLit
				return false
			}
			return purity.MayBePure(fn)
		}
	)
	// calls returns whether e is a call that may be pure, through what leaves no trace in
	// the IR or stands for a branch. read is called for variables in place of a call.
	var calls func(e ast.Expr, read func(*types.Var)) bool
	calls = func(e ast.Expr, read func(*types.Var)) bool {
		switch e := ast.Unparen(e).(type) {
		case *ast.Ident:
			if v, ok := f.Info.Uses[e].(*types.Var); ok {
				read(v)
			}
		case *ast.UnaryExpr:
			return e.Op == token.NOT && calls(e.X, read)
		case *ast.BinaryExpr:
			if e.Op == token.LAND || e.Op == token.LOR {
				x := calls(e.X, read)
				return calls(e.Y, read) || x
			}
		case *ast.CallExpr:
			if f.Info.Types[e.Fun].IsType() && len(e.Args) == 1 {
				return calls(e.Args[0], read)
			}
			return mayBeOne(e)
		}
		return false
	}
	unread := func(v *types.Var) { reads[v]-- }
	drop := func(e ast.Expr) { found = calls(e, unread) || found }
	assign := func(lhs, rhs ast.Expr) {
		id, ok := ast.Unparen(lhs).(*ast.Ident)
		if !ok {
			return // it is stored in memory
		}
		if id.Name == "_" {
			drop(rhs)
			return
		}
		v, ok := f.Info.ObjectOf(id).(*types.Var)
		if !ok || v.Pkg() != nil && v.Parent() == v.Pkg().Scope() {
			return
		}
		if calls(rhs, unread) {
			assigns = append(assigns, assigned{v})
		}
	}
	set := func(e ast.Expr) {
		if id, ok := ast.Unparen(e).(*ast.Ident); ok {
			if v, ok := f.Info.ObjectOf(id).(*types.Var); ok {
				sets[v]++
				if f.Info.Uses[id] != nil {
					reads[v]-- // it is no read
				}
			}
		}
	}
	allBlank := func(es []ast.Expr) bool {
		for _, e := range es {
			if id, ok := e.(*ast.Ident); !ok || id.Name != "_" {
				return false
			}
		}
		return true
	}
	return false, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil:
			for _, a := range assigns {
				found = found || sets[a.to] != 1 || reads[a.to] <= 0
			}
			return found || values && dynamic
		case *ast.Ident:
			switch obj := f.Info.Uses[n].(type) {
			case *types.Var:
				reads[obj]++
			case *types.Func:
				values = values || !called[n] && purity.MayBePure(obj)
			}
		case *ast.CallExpr:
			if id := calledName(n); id != nil {
				called[id] = true
			}
		case *ast.ExprStmt:
			drop(n.X)
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				set(l)
			}
			switch {
			case n.Tok != token.ASSIGN && n.Tok != token.DEFINE:
			case len(n.Lhs) == len(n.Rhs):
				for i, r := range n.Rhs {
					assign(n.Lhs[i], r)
				}
			case allBlank(n.Lhs):
				drop(n.Rhs[0])
			}
		case *ast.IncDecStmt:
			set(n.X)
		case *ast.ValueSpec:
			blank := true
			for i, name := range n.Names {
				set(name)
				if len(n.Values) == len(n.Names) {
					assign(name, n.Values[i])
				}
				blank = blank && name.Name == "_"
			}
			if blank && len(n.Values) == 1 {
				drop(n.Values[0])
			}
		case *ast.RangeStmt:
			if n.Key != nil {
				set(n.Key)
			}
			if n.Value != nil {
				set(n.Value)
			}
			drop(n.X) // only the length of an array matters
		// Without code in the branches, no branch is left in the IR.
		case *ast.IfStmt:
			if empty(n.Body) && (n.Else == nil || empty(n.Else)) {
				drop(n.Cond)
			}
		case *ast.ForStmt:
			if n.Cond != nil && empty(n.Body) {
				drop(n.Cond)
			}
		case *ast.SwitchStmt:
			if n.Tag != nil {
				drop(n.Tag)
				break
			}
			for _, c := range n.Body.List {
				if c := c.(*ast.CaseClause); empty(&ast.BlockStmt{List: c.Body}) {
					for _, e := range c.List {
						drop(e)
					}
				}
			}
		case *ast.TypeSwitchStmt:
			switch a := n.Assign.(type) {
			case *ast.AssignStmt:
				drop(ast.Unparen(a.Rhs[0]).(*ast.TypeAssertExpr).X)
			case *ast.ExprStmt:
				drop(ast.Unparen(a.X).(*ast.TypeAssertExpr).X)
			}
		}
		return found
	}
}

// hasPureCall reports whether f refers to any function that may be pure, without which
// dropsResult has nothing to look for.
func hasPureCall(f *buildir.Func) bool {
	found := false
	ast.Inspect(f.Decl, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && !found {
			fn, ok := f.Info.Uses[id].(*types.Func)
			found = ok && purity.MayBePure(fn)
		}
		return !found
	})
	return found
}

// calledName returns the identifier that names what a call calls, or nil.
func calledName(call *ast.CallExpr) *ast.Ident {
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		return fun
	case *ast.SelectorExpr:
		return fun.Sel
	}
	return nil
}

// empty reports whether a statement does nothing but maybe jump.
func empty(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.EmptyStmt, *ast.BranchStmt, *ast.DeclStmt:
		return true
	case *ast.ReturnStmt:
		return len(s.Results) == 0
	case *ast.LabeledStmt:
		return empty(s.Stmt)
	case *ast.BlockStmt:
		for _, s := range s.List {
			if !empty(s) {
				return false
			}
		}
		return true
	case *ast.IfStmt:
		return s.Init == nil && empty(s.Body) && (s.Else == nil || empty(s.Else))
	}
	return false
}
