package linters

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"github.com/alingse/nilnesserr"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
)

func init() { register(nilnesserrLinter()) }

func nilnesserrLinter() *Linter {
	a, err := nilnesserr.NewAnalyzer(nilnesserr.LinterSetting{})
	if err != nil {
		panic(fmt.Sprintf("nilnesserr: %v", err))
	}
	run := a.Run
	// The SSA form of a package costs far more than the rule itself, so only the
	// functions get one whose syntax leaves something to report.
	a.Requires = []*analysis.Analyzer{ctrlflow.Analyzer}
	a.Run = func(pass *analysis.Pass) (any, error) {
		files := nilErrorCandidates(pass.TypesInfo, pass.Files)
		if files == nil {
			return nil, nil
		}
		build := *pass
		build.Analyzer, build.Files = buildssa.Analyzer, files
		ssa, err := buildssa.Analyzer.Run(&build)
		if err != nil {
			return nil, err
		}
		check := *pass
		check.ResultOf = map[*analysis.Analyzer]any{buildssa.Analyzer: ssa}
		return run(&check)
	}
	l := &Linter{Name: "nilnesserr"}
	l.Checks = []*Check{{Name: "nilness-error", Analyzer: a, Default: true, IgnoresGoMod: true}}
	return l
}

// nilErrorCandidates returns the files without the bodies of the functions that
// have no finding, as if those were written in assembly, and nil when none is
// left that can have one.
func nilErrorCandidates(info *types.Info, files []*ast.File) []*ast.File {
	some := false
	out := make([]*ast.File, len(files))
	for i, f := range files {
		file := *f
		file.Decls = slices.Clone(f.Decls)
		for j, d := range f.Decls {
			if usesCheckedErrorLater(info, d) {
				some = true
			} else if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				external := *fn
				external.Body = nil
				file.Decls[j] = &external
			}
		}
		out[i] = &file
	}
	if !some {
		return nil
	}
	return out
}

var (
	errorType      = types.Universe.Lookup("error").Type()
	errorInterface = errorType.Underlying().(*types.Interface)
)

// usesCheckedErrorLater reports whether root may compare a variable with nil,
// then an error with nil, and then use the variable before it is assigned again.
// nilnesserr reports nothing else. It goes by conditions that dominate a use, and
// without goto, those also come before it in the order in which walk goes.
//
// It may say yes for code without a finding, and never no for code with one.
func usesCheckedErrorLater(info *types.Info, root ast.Node) bool {
	s := &errorUses{info: info, last: map[types.Object]int{}, copies: map[types.Object][]types.Object{}}
	s.walk(root)
	return s.found
}

type errorUses struct {
	info *types.Info
	// serial counts the comparisons so far. last has, for a variable that one of
	// them may have shown to be nil, the serial of that one.
	serial int
	last   map[types.Object]int
	copies map[types.Object][]types.Object
	found  bool
}

// always is for errorUses.last: every comparison comes later.
const always = -1

// variable returns the variable that an expression has the value of, or nil.
func (s *errorUses) variable(e ast.Expr) types.Object {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		if v, ok := s.info.ObjectOf(e).(*types.Var); ok {
			return v
		}
	case *ast.CallExpr:
		if s.info.Types[e.Fun].IsType() && len(e.Args) == 1 {
			return s.variable(e.Args[0])
		}
	}
	return nil
}

// mark sets last for a variable, and marks all that may hold the same value.
func (s *errorUses) mark(o types.Object, serial int) {
	if o == nil {
		return
	}
	seen := map[types.Object]bool{o: true}
	for todo := []types.Object{o}; len(todo) > 0; todo = todo[1:] {
		s.last[todo[0]] = serial
		serial = always
		for _, c := range s.copies[todo[0]] {
			if !seen[c] {
				seen[c], todo = true, append(todo, c)
			}
		}
	}
}

func (s *errorUses) use(o types.Object) {
	if n, ok := s.last[o]; ok && n < s.serial {
		s.found = true
	}
}

// copied notes that to has the value of from. marked tells whether last has it.
func (s *errorUses) copied(to, from types.Object, marked bool) {
	if to == nil || from == nil {
		return
	}
	s.copies[to] = append(s.copies[to], from)
	s.copies[from] = append(s.copies[from], to)
	if marked {
		s.last[to] = always
	}
}

func (s *errorUses) marked(o types.Object) bool {
	_, ok := s.last[o]
	return ok
}

func (s *errorUses) walk(root ast.Node) {
	if root == nil {
		return
	}
	ast.Inspect(root, func(n ast.Node) bool {
		if s.found {
			return false
		}
		switch n := n.(type) {
		case *ast.BlockStmt:
			s.branch(n.List)
			return false
		case *ast.CommClause:
			if n.Comm != nil {
				s.walk(n.Comm)
			}
			s.branch(n.Body)
			return false
		case *ast.ForStmt:
			if n.Init != nil {
				s.walk(n.Init)
			}
			if n.Cond != nil {
				s.walk(n.Cond)
			}
			// ast.Inspect goes to Post first, which runs after the body, if it runs.
			body := n.Body.List
			if n.Post != nil {
				body = append(slices.Clone(body), n.Post)
			}
			s.branch(body)
			return false
		case *ast.SwitchStmt:
			s.switched(n)
			return false
		case *ast.TypeSwitchStmt:
			s.typeSwitched(n)
			return false
		case *ast.BranchStmt:
			s.found = n.Tok == token.GOTO
			return false
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				s.walk(n.X)
				s.walk(n.Y)
				s.compare(n.X, n.Y)
				return false
			}
		case *ast.AssignStmt:
			s.assign(n.Lhs, n.Rhs)
			return false
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, id := range n.Names {
				lhs[i] = id
			}
			s.assign(lhs, n.Values)
			return false
		case *ast.ReturnStmt:
			if len(n.Results) == 0 {
				for o := range s.last {
					if o.(*types.Var).Kind() == types.ResultVar {
						s.use(o)
					}
				}
			}
		case *ast.Ident:
			s.use(s.info.Uses[n])
		}
		return true
	})
}

// branch walks statements that need not run. An assignment there says nothing
// about the paths around them.
func (s *errorUses) branch(list []ast.Stmt) {
	before := maps.Clone(s.last)
	for _, stmt := range list {
		s.walk(stmt)
	}
	maps.Copy(s.last, before)
}

// clauses returns those of a switch in the order in which they are tried.
func clauses(body *ast.BlockStmt) []*ast.CaseClause {
	var out, def []*ast.CaseClause
	for _, stmt := range body.List {
		if c := stmt.(*ast.CaseClause); c.List == nil {
			def = append(def, c)
		} else {
			out = append(out, c)
		}
	}
	return append(out, def...)
}

func (s *errorUses) switched(n *ast.SwitchStmt) {
	if n.Init != nil {
		s.walk(n.Init)
	}
	if n.Tag != nil {
		s.walk(n.Tag)
	}
	for _, c := range clauses(n.Body) {
		for _, e := range c.List {
			s.walk(e)
			if n.Tag != nil {
				s.compare(n.Tag, e)
			}
		}
		s.branch(c.Body)
	}
}

func (s *errorUses) typeSwitched(n *ast.TypeSwitchStmt) {
	if n.Init != nil {
		s.walk(n.Init)
	}
	var x ast.Expr
	switch a := n.Assign.(type) {
	case *ast.ExprStmt:
		x = ast.Unparen(a.X).(*ast.TypeAssertExpr).X
	case *ast.AssignStmt:
		x = ast.Unparen(a.Rhs[0]).(*ast.TypeAssertExpr).X
	}
	s.walk(x)
	for _, c := range clauses(n.Body) {
		for _, e := range c.List {
			if s.info.Types[e].IsNil() {
				s.compare(x, e)
			}
		}
		if o := s.info.Implicits[c]; o != nil {
			from := s.variable(x)
			s.copied(o, from, s.marked(from))
		}
		s.branch(c.Body)
	}
}

// compare handles an equality of two operands that were walked before.
func (s *errorUses) compare(x, y ast.Expr) {
	nilable := func(e ast.Expr) bool {
		t := s.info.TypeOf(e)
		return t != nil && (types.IsInterface(t) || types.Implements(t, errorInterface)) || s.info.Types[e].IsNil()
	}
	if !nilable(x) || !nilable(y) {
		return
	}
	s.serial++
	// An error compared with nil is itself the latest one, which says nothing about
	// its own later uses. A copy, or a value that a use converts, is another one.
	serial := always
	if xnil, ynil := s.info.Types[x].IsNil(), s.info.Types[y].IsNil(); xnil || ynil {
		if e := map[bool]ast.Expr{true: y, false: x}[xnil]; types.Identical(s.info.TypeOf(e), errorType) {
			serial = s.serial
		}
	}
	for _, e := range []ast.Expr{x, y} {
		s.mark(s.variable(e), serial)
	}
}

func (s *errorUses) assign(lhs, rhs []ast.Expr) {
	for _, r := range rhs {
		s.walk(r)
	}
	// The right side has the values from before, as in `a, b = b, a`.
	marked := make([]bool, len(rhs))
	for i, r := range rhs {
		marked[i] = s.marked(s.variable(r))
	}
	for _, l := range lhs {
		if o := s.variable(l); o != nil {
			delete(s.last, o)
		} else {
			s.walk(l)
		}
	}
	if len(lhs) == len(rhs) {
		for i := range lhs {
			s.copied(s.variable(lhs[i]), s.variable(rhs[i]), marked[i])
		}
	}
	// `e, ok := x.(T)` leaves e nil where ok is false.
	if len(lhs) == 2 && len(rhs) == 1 {
		if _, ok := ast.Unparen(rhs[0]).(*ast.TypeAssertExpr); ok {
			s.mark(s.variable(lhs[0]), always)
		}
	}
}
