package pattern

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"iter"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
)

// Analyzer runs the rule with resolved options.
func (r *Rule) Analyzer(opts func() map[string]any) *analysis.Analyzer {
	a := &analysis.Analyzer{
		Name:     "local/" + r.Name,
		Doc:      r.Message,
		Requires: []*analysis.Analyzer{inspect.Analyzer, indexAnalyzer},
	}
	a.Run = func(pass *analysis.Pass) (any, error) {
		r.run(pass, opts(), nil)
		return nil, nil
	}
	return a
}

// run reports the matches of the rule. skipped is told why a match gets no fix
// from a rule that has one; it can be nil.
func (r *Rule) run(pass *analysis.Pass, opts map[string]any, skipped func(error)) {
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	index := pass.ResultOf[indexAnalyzer].(callIndex)
	if r.fix != nil {
		x := &replacer{pass: pass, fix: r.fix, skipped: skipped, sources: map[*token.File]*source{}}
		for at := range r.starts(ins, index, opts) {
			r.runAtWithFix(x, at, opts)
		}
		return
	}
	r.runAt(pass, r.starts(ins, index, opts), opts)
}

// runAt reports the matches that start at one of the nodes of starts.
func (r *Rule) runAt(pass *analysis.Pass, starts iter.Seq[inspector.Cursor], opts map[string]any) {
	for at := range starts {
		matched := at.Node()
		at := r.subject(at)
		n := at.Node()
		r.pattern.candidates(pass.Fset, matched, nil, false, func(b binding, stmts []ast.Stmt) bool {
			m := &matcher{fset: pass.Fset, b: b}
			if r.accepts(pass, m, at, stmts, opts) {
				pass.Report(analysis.Diagnostic{Pos: n.Pos(), End: n.End(), Message: r.message(m, b)})
				return false
			}
			// What a match contains differs between the statements of a
			// block, so one that has or not-has drops does not settle it.
			return len(r.has)+len(r.notHas) > 0
		})
	}
}

// subject returns the node that a finding is about when the pattern matches at
// at: for an import that is alone in its declaration, the declaration, which a
// fix replaces.
func (r *Rule) subject(at inspector.Cursor) inspector.Cursor {
	if _, ok := r.pattern.root.(*ast.ImportSpec); ok && len(at.Parent().Node().(*ast.GenDecl).Specs) == 1 {
		return at.Parent()
	}
	return at
}

// accepts applies the conditions and the surrounding patterns to a match of
// the rule's pattern.
func (r *Rule) accepts(pass *analysis.Pass, m *matcher, at inspector.Cursor, stmts []ast.Stmt, opts map[string]any) bool {
	n := at.Node()
	for mv, c := range r.Where {
		// A name of has alone is checked on what has matches.
		if slices.Contains(r.pattern.vars, mv) && !c.holds(pass, m, m.b.get(mv), opts) {
			return false
		}
	}
	for _, in := range r.inside {
		if !enclosedBy(pass, in, at) {
			return false
		}
	}
	for _, out := range r.outside {
		if enclosedBy(pass, out, at) {
			return false
		}
	}
	// whereHas applies the conditions on the names a pattern of has adds.
	whereHas := func(c *compiled, b binding) bool {
		hm := &matcher{fset: pass.Fset, b: b}
		for _, mv := range c.vars {
			cond, ok := r.Where[mv]
			if ok && !slices.Contains(r.pattern.vars, mv) && !cond.holds(pass, hm, b.get(mv), opts) {
				return false
			}
		}
		return true
	}
	if len(r.has) > 0 && !matchInside(pass.Fset, r.has, n, stmts, m.b, whereHas) {
		return false
	}
	return !matchInside(pass.Fset, r.notHas, n, stmts, m.b, func(*compiled, binding) bool { return true })
}

func enclosedBy(pass *analysis.Pass, c *compiled, at inspector.Cursor) bool {
	child := at
	for a := range at.Enclosing() {
		if a == at {
			continue
		}
		from := child.ParentEdgeKind()
		child = a
		// The statements of a clause do not enclose its expressions or its
		// communication, which run before them.
		if c.root == nil && (from == edge.CaseClause_List || from == edge.CommClause_Comm) {
			continue
		}
		if _, ok := c.matchAt(pass.Fset, a.Node(), nil); ok {
			return true
		}
	}
	return false
}

// matchInside reports whether one of patterns has a match that accept takes
// inside the match of n: below n, or in stmts, the statements of n that a
// statement sequence matched.
func matchInside(fset *token.FileSet, patterns []*compiled, n ast.Node, stmts []ast.Stmt, bound binding, accept func(*compiled, binding) bool) bool {
	if len(patterns) == 0 {
		return false
	}
	found := false
	try := func(c *compiled, d ast.Node) {
		c.candidates(fset, d, bound, true, func(b binding, _ []ast.Stmt) bool {
			found = found || accept(c, b)
			return !found
		})
	}
	// The statements the match itself spans are not the whole list of a node,
	// and neither is the body of a match that is a clause, which is not tried
	// itself.
	sequences := func(list []ast.Stmt) {
		for _, c := range patterns {
			if c.root == nil {
				try(c, &ast.BlockStmt{List: list})
			}
		}
	}
	visit := func(d ast.Node) bool {
		switch d.(type) {
		case nil, *ast.CommentGroup:
			return false
		}
		if d != n || stmts != nil {
			for _, c := range patterns {
				try(c, d)
			}
		} else if body, ok := clauseBody(d); ok {
			sequences(body)
		}
		return !found
	}
	if stmts == nil {
		ast.Inspect(n, visit)
		return found
	}
	sequences(stmts)
	for _, s := range stmts {
		ast.Inspect(s, visit)
	}
	return found
}

var ref = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func (r *Rule) message(m *matcher, b binding) string {
	return ref.ReplaceAllStringFunc(r.Message, func(s string) string {
		name := s[1 : len(s)-1]
		if n := b.get(name); n != nil {
			return m.text(n)
		}
		return s
	})
}

func (c Cond) holds(pass *analysis.Pass, m *matcher, n ast.Node, opts map[string]any) bool {
	return c.check(pass, m, n, opts) && (c.Not == nil || !c.Not.holds(pass, m, n, opts))
}

func (c Cond) check(pass *analysis.Pass, m *matcher, n ast.Node, opts map[string]any) bool {
	if n == nil {
		return false
	}
	expr, _ := n.(ast.Expr)
	var t types.Type
	if expr != nil {
		t = pass.TypesInfo.TypeOf(expr)
	}
	if c.Type != "" {
		if t == nil || !typeIs(t, c.Type) {
			return false
		}
	}
	if c.Implements != "" {
		iface := lookupType(pass.Pkg, c.Implements)
		it, ok := iface.(*types.Interface)
		if iface != nil {
			it, ok = iface.Underlying().(*types.Interface)
		}
		if t == nil || !ok || !types.Implements(t, it) && !types.Implements(types.NewPointer(t), it) {
			return false
		}
	}
	if c.Assignable != "" {
		to := lookupType(pass.Pkg, c.Assignable)
		if t == nil || to == nil || !types.AssignableTo(t, to) {
			return false
		}
	}
	if c.Object != nil {
		obj := objectOf(pass.TypesInfo, n)
		if obj == nil || !slices.Contains(c.Object.names(opts), qualified(obj)) {
			return false
		}
	}
	if c.textPattern != nil && !c.textPattern.MatchString(m.text(n)) {
		return false
	}
	return true
}

func (o *ObjCond) names(opts map[string]any) []string {
	switch in := o.In.(type) {
	case string:
		list, _ := opts[strings.TrimPrefix(in, "$options.")].([]string)
		return list
	case []any:
		out := make([]string, 0, len(in))
		for _, e := range in {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// FindsByName reports whether a condition of the rule names a type of
// another package, which lookupType finds among the imports by name.
func (r *Rule) FindsByName() bool {
	for _, c := range r.Where {
		if c.findsByName() {
			return true
		}
	}
	return false
}

func (c Cond) findsByName() bool {
	if strings.Contains(c.Implements, ".") || strings.Contains(c.Assignable, ".") {
		return true
	}
	return c.Not != nil && c.Not.findsByName()
}

// lookupType resolves a type name: a predeclared name, or pkg.Name for a
// package the linted package imports, directly or not.
func lookupType(pkg *types.Package, name string) types.Type {
	if !strings.Contains(name, ".") {
		if obj := types.Universe.Lookup(name); obj != nil {
			return obj.Type()
		}
		if obj := pkg.Scope().Lookup(name); obj != nil {
			return obj.Type()
		}
		return nil
	}
	i := strings.LastIndex(name, ".")
	path, sel := name[:i], name[i+1:]
	seen := map[*types.Package]bool{}
	var find func(p *types.Package) types.Type
	find = func(p *types.Package) types.Type {
		if seen[p] {
			return nil
		}
		seen[p] = true
		if p.Path() == path || p.Name() == path {
			if obj := p.Scope().Lookup(sel); obj != nil {
				if _, ok := obj.(*types.TypeName); ok {
					return obj.Type()
				}
			}
		}
		for _, imp := range p.Imports() {
			if t := find(imp); t != nil {
				return t
			}
		}
		return nil
	}
	return find(pkg)
}

func objectOf(info *types.Info, n ast.Node) types.Object {
	switch n := n.(type) {
	case *ast.Ident:
		return info.ObjectOf(n)
	case *ast.SelectorExpr:
		return info.ObjectOf(n.Sel)
	case *ast.IndexExpr:
		return objectOf(info, n.X)
	case *ast.IndexListExpr:
		return objectOf(info, n.X)
	case *ast.ParenExpr:
		return objectOf(info, n.X)
	}
	return nil
}

// qualified names an object as in rule files: time.Now for a function,
// (net/http.Client).Do for a method.
func qualified(obj types.Object) string {
	if obj.Pkg() == nil {
		return obj.Name()
	}
	if fn, ok := obj.(*types.Func); ok {
		if sig := fn.Type().(*types.Signature); sig.Recv() != nil {
			recv := sig.Recv().Type()
			if p, ok := recv.(*types.Pointer); ok {
				recv = p.Elem()
			}
			if named, ok := types.Unalias(recv).(*types.Named); ok {
				return fmt.Sprintf("(%s.%s).%s", named.Obj().Pkg().Path(), named.Obj().Name(), fn.Name())
			}
		}
	}
	return obj.Pkg().Path() + "." + obj.Name()
}
