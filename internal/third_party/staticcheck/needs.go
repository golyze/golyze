package staticcheck

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/cfg"
	xtypeutil "golang.org/x/tools/go/types/typeutil"
	"honnef.co/go/tools/analysis/facts/purity"
	"honnef.co/go/tools/staticcheck/sa1023"
	"honnef.co/go/tools/staticcheck/sa1025"
	"honnef.co/go/tools/staticcheck/sa2002"
	"honnef.co/go/tools/staticcheck/sa2003"
	"honnef.co/go/tools/staticcheck/sa4005"
	"honnef.co/go/tools/staticcheck/sa4008"
	"honnef.co/go/tools/staticcheck/sa4012"
	"honnef.co/go/tools/staticcheck/sa4017"
	"honnef.co/go/tools/staticcheck/sa5000"
	"honnef.co/go/tools/staticcheck/sa5005"
	"honnef.co/go/tools/staticcheck/sa5007"
	"honnef.co/go/tools/staticcheck/sa5012"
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
	buildir.Needs(sa4008.Analyzer, mayNotCount)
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

func init() {
	buildir.ReadsCallees(sa2002.Analyzer, endsTest)
	buildir.ReadsCallees(sa5012.Analyzer, needsEven)
}

// endsTest is of SA2002, which reports a go statement when the function that it starts
// calls a method of testing.T that only the goroutine of the test may.
func endsTest(pass *analysis.Pass) func(*ast.FuncDecl) bool {
	var calls []token.Pos
	for id, obj := range pass.TypesInfo.Uses {
		fn, ok := obj.(*types.Func)
		if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "testing" {
			continue
		}
		switch fn.Name() {
		case "FailNow", "Fatal", "Fatalf", "SkipNow", "Skip", "Skipf":
			calls = append(calls, id.Pos())
		}
	}
	return func(fd *ast.FuncDecl) bool {
		return slices.ContainsFunc(calls, func(pos token.Pos) bool { return fd.Pos() <= pos && pos < fd.End() })
	}
}

// needsEven is of SA5012, which reports a call with an odd number of elements when the
// function panics for one, or passes its parameter on to one that does.
func needsEven(pass *analysis.Pass) func(*ast.FuncDecl) bool {
	isSlice := func(e ast.Expr) bool {
		t := pass.TypesInfo.TypeOf(e)
		if t == nil {
			return false
		}
		_, ok := t.Underlying().(*types.Slice)
		return ok
	}
	return func(fd *ast.FuncDecl) (found bool) {
		if !slices.ContainsFunc(fd.Type.Params.List, func(p *ast.Field) bool {
			_, variadic := p.Type.(*ast.Ellipsis)
			return variadic || isSlice(p.Type)
		}) {
			return false
		}
		left := mayHaveLeft(pass, fd.Body)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if n != nil && left.IsValid() && n.Pos() >= left {
				return false
			}
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BinaryExpr:
				found = found || n.Op == token.REM
			case *ast.AssignStmt:
				found = found || n.Tok == token.REM_ASSIGN
			case *ast.CallExpr:
				if tv := pass.TypesInfo.Types[n.Fun]; !tv.IsBuiltin() && !tv.IsType() {
					found = found || slices.ContainsFunc(n.Args, func(e ast.Expr) bool {
						_, ok := ast.Unparen(e).(*ast.Ident)
						return ok && isSlice(e)
					})
				}
			}
			return !found
		})
		return found
	}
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
func mayNotCount(f *buildir.Func) (bool, func(ast.Node) bool) {
	var (
		loops []*ast.ForStmt // those that count what they compare
		lits  []*ast.FuncLit
	)
	return false, func(n ast.Node) bool {
		switch n := n.(type) {
		case nil:
			return len(loops) > 0 && !goOn(f, lits, loops)
		case *ast.FuncLit:
			lits = append(lits, n)
		case *ast.ForStmt:
			init, ok := n.Init.(*ast.AssignStmt)
			if !ok || len(init.Lhs) != 1 {
				return false
			}
			cond, ok := n.Cond.(*ast.BinaryExpr)
			if !ok {
				return false
			}
			x, ok := cond.X.(*ast.Ident)
			if !ok {
				return false
			}
			post, ok := n.Post.(*ast.IncDecStmt)
			if !ok {
				return false
			}
			counts, ok := ast.Unparen(post.X).(*ast.Ident)
			if !ok || f.Info.ObjectOf(counts) != f.Info.ObjectOf(x) {
				return true
			}
			loops = append(loops, n)
		}
		return false
	}
}

// goOn reports whether each of the loops surely gets from its body to its post statement.
func goOn(f *buildir.Func, lits []*ast.FuncLit, loops []*ast.ForStmt) bool {
	on := 0
	known := eachBlock(f, lits, func(b *cfg.Block) bool {
		if !b.Live {
			return true
		}
		if loop, ok := b.Stmt.(*ast.ForStmt); ok && b.Kind == cfg.KindForPost && slices.Contains(loops, loop) {
			on++
		}
		return !stopsUnseen(f, b, func(n ast.Node) bool {
			return slices.ContainsFunc(loops, func(l *ast.ForStmt) bool { return l.Pos() <= n.Pos() && n.Pos() < l.End() })
		})
	})
	return known && on == len(loops)
}

// eachBlock calls visit for the blocks of the control flow graphs of a function and of the
// literals in it, until visit returns false. It reports whether it went through all.
func eachBlock(f *buildir.Func, lits []*ast.FuncLit, visit func(*cfg.Block) bool) bool {
	each := func(g *cfg.CFG) bool {
		if g == nil {
			return false // ctrlflow makes none for the functions that it knows by name
		}
		for _, b := range g.Blocks {
			if !visit(b) {
				return false
			}
		}
		return true
	}
	if !each(f.CFGs.FuncDecl(f.Decl)) {
		return false
	}
	for _, lit := range lits {
		if !each(f.CFGs.FuncLit(lit)) {
			return false
		}
	}
	return true
}

// stopsUnseen reports whether a block may go on in the control flow graph where it ends in
// the IR: the graph sees a call that never returns only when it is a statement, and the IR
// sees it in any expression. Only the nodes for which in returns true count.
func stopsUnseen(f *buildir.Func, b *cfg.Block, in func(ast.Node) bool) bool {
	for i, n := range b.Nodes {
		if i == len(b.Nodes)-1 && len(b.Succs) == 0 || !in(n) {
			continue
		}
		found := false
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.Ident:
				switch obj := f.Info.Uses[n].(type) {
				case *types.Func:
					found = found || f.NoReturn(obj)
				case *types.Builtin:
					found = found || obj.Name() == "panic"
				}
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

// setsNilMap is of SA5000, which looks for an assignment to an element of a map that is
// known to be nil: a variable that starts so, one from new, or a nil that is written as one.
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
	// toNil notes that a nil becomes a value of the type of to. The type that go/types has
	// for the nil itself is untyped.
	toNil := func(to, e ast.Expr) {
		if id, ok := ast.Unparen(e).(*ast.Ident); ok && isMap(to) {
			_, ok := f.Info.Uses[id].(*types.Nil)
			isNil = isNil || ok
		}
	}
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
		case *ast.CallExpr:
			if len(n.Args) == 1 && f.Info.Types[n.Fun].IsType() {
				toNil(n.Fun, n.Args[0])
			}
			if b, ok := f.Info.Uses[calledName(n)].(*types.Builtin); ok && b.Name() == "new" {
				isNil = isNil || isMap(n.Args[0])
			}
		case *ast.AssignStmt:
			if len(n.Lhs) == len(n.Rhs) {
				for i, r := range n.Rhs {
					toNil(n.Lhs[i], r)
				}
			}
		case *ast.ValueSpec:
			if len(n.Values) == 0 && isMap(n.Type) {
				isNil = true
			}
			for _, v := range n.Values {
				toNil(n.Names[0], v)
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
// read when it is set once and appears anywhere but where the IR may not refer to it.
func dropsResult(f *buildir.Func) (bool, func(ast.Node) bool) {
	pure := false // the function refers to one that may be pure
	return false, func(n ast.Node) bool {
		if n == nil && pure {
			visit := resultsDropped(f)
			ast.Inspect(f.Decl, func(n ast.Node) bool { return n != nil && !visit(n) })
			return visit(nil)
		}
		if id, ok := n.(*ast.Ident); ok && !pure {
			fn, ok := f.Info.Uses[id].(*types.Func)
			pure = ok && purity.MayBePure(fn)
		}
		return false
	}
}

func resultsDropped(f *buildir.Func) func(ast.Node) bool {
	var (
		found    bool
		values   bool // a function that may be pure is used other than in a call
		dynamic  bool // the result of a call of a value is dropped
		called   = map[*ast.Ident]bool{}
		sets     = map[*types.Var]int{}
		reads    = map[*types.Var]int{}
		assigns  []*types.Var
		lits     []*ast.FuncLit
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
	// unreadIn is for what the IR has nothing of.
	unreadIn := func(n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				if v, ok := f.Info.Uses[id].(*types.Var); ok {
					unread(v)
				}
			}
			return true
		})
	}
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
			assigns = append(assigns, v)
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
	return func(n ast.Node) bool {
		switch n := n.(type) {
		case nil:
			if !found && len(assigns) > 0 {
				found = !eachBlock(f, lits, func(b *cfg.Block) bool {
					if b.Live {
						return !stopsUnseen(f, b, func(ast.Node) bool { return true })
					}
					for _, n := range b.Nodes {
						unreadIn(n)
					}
					return true
				})
			}
			for _, v := range assigns {
				found = found || sets[v] != 1 || reads[v] <= 0
			}
			return found || values && dynamic
		case *ast.FuncLit:
			lits = append(lits, n)
		case *ast.Ident:
			switch obj := f.Info.Uses[n].(type) {
			case *types.Var:
				reads[obj]++
			case *types.Func:
				values = values || !called[n] && purity.MayBePure(obj)
				// Nothing after a call that never returns can refer to its result.
				found = found || f.NoReturn(obj) && purity.MayBePure(obj)
			}
		case *ast.CallExpr:
			if id := calledName(n); id != nil {
				called[id] = true
			}
			if f.Info.Types[n].Value != nil {
				unreadIn(n) // as in len of an array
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
			if empty(n.Body) && empty(n.Else) {
				drop(n.Cond)
			}
		case *ast.ForStmt:
			if n.Cond != nil && empty(n.Body) {
				drop(n.Cond)
			}
		case *ast.SwitchStmt:
			if n.Tag != nil {
				drop(n.Tag)
				if f.Info.Types[n.Tag].Value == nil {
					break
				}
			}
			for _, c := range n.Body.List {
				if empty(c) {
					for _, e := range c.(*ast.CaseClause).List {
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

// empty reports whether the IR may have nothing of a statement but a jump.
func empty(s ast.Stmt) bool {
	all := func(l []ast.Stmt) bool { return !slices.ContainsFunc(l, func(s ast.Stmt) bool { return !empty(s) }) }
	switch s := s.(type) {
	case nil, *ast.EmptyStmt, *ast.BranchStmt, *ast.DeclStmt:
		return true
	case *ast.ReturnStmt:
		return len(s.Results) == 0
	case *ast.LabeledStmt:
		return empty(s.Stmt)
	case *ast.BlockStmt:
		return all(s.List)
	case *ast.IfStmt:
		return s.Init == nil && empty(s.Body) && empty(s.Else)
	case *ast.ForStmt:
		return s.Init == nil && s.Cond == nil && empty(s.Body)
	case *ast.SwitchStmt:
		return s.Init == nil && empty(s.Body)
	case *ast.SelectStmt:
		return empty(s.Body)
	case *ast.CaseClause:
		return all(s.Body)
	case *ast.CommClause:
		return s.Comm == nil && all(s.Body)
	}
	return false
}

// mayHaveLeft returns the end of the first statement of body after which the function may have
// returned, as in if len(s) == 0 { return }. It returns no position when there is none that
// is certain to be one in the IR too. SA5012 looks only at what runs whenever the function
// returns, so nothing further down.
func mayHaveLeft(pass *analysis.Pass, body *ast.BlockStmt) token.Pos {
	for _, s := range body.List {
		switch s := s.(type) {
		case *ast.LabeledStmt:
			return token.NoPos // a goto can lead back
		case *ast.IfStmt:
			if pass.TypesInfo.Types[s.Cond].Value == nil && returns(pass, s.Body) {
				return s.End()
			}
		}
	}
	return token.NoPos
}

// returns reports whether b ends with a return that is certain to be reached.
func returns(pass *analysis.Pass, b *ast.BlockStmt) bool {
	for _, s := range b.List {
		switch s.(type) {
		case *ast.ExprStmt:
		case *ast.ReturnStmt:
			return !callsByName(pass, b)
		default:
			return false
		}
	}
	return false
}

// callsByName reports whether n has a call of anything but an interface method. Some
// functions do not return, and the IR knows which when a call names one.
func callsByName(pass *analysis.Pass, n ast.Node) (found bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			fn, ok := xtypeutil.Callee(pass.TypesInfo, call).(*types.Func)
			found = found || !ok || fn.Signature().Recv() == nil || !types.IsInterface(fn.Signature().Recv().Type())
		}
		return !found
	})
	return found
}
