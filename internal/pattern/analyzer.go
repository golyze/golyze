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
		Requires: []*analysis.Analyzer{inspect.Analyzer, syntaxAnalyzer},
	}
	a.Run = func(pass *analysis.Pass) (any, error) {
		code := *pass.ResultOf[syntaxAnalyzer].(*syntax)
		if len(code.cgo) == 0 {
			// The driver leaves generated files out of this one.
			code.inspector = pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
		}
		r.run(r.env(pass, &code, opts()), nil)
		return nil, nil
	}
	return a
}

// env is what the conditions of a rule are checked against.
type env struct {
	*analysis.Pass
	code  *syntax // instead of the files and the types of Pass
	opts  map[string]any
	types *typeNames
	// missing is what a condition on a type that does not exist comes to.
	missing truth
	texts   map[string]*regexp.Regexp        // of the options in text, compiled when used
	spanned map[sequenceIn]map[ast.Stmt]bool // what spannedIn returned
}

// sequenceIn is a statement sequence and the node with the list it is matched in.
type sequenceIn struct {
	c  *compiled
	in ast.Node
}

func (r *Rule) env(pass *analysis.Pass, code *syntax, opts map[string]any) *env {
	return &env{Pass: pass, code: code, opts: opts, types: newTypeNames(pass.Pkg, r.Outside), missing: unknown}
}

// value returns the text of a condition, or that of the option it refers to.
func (e *env) value(text string) string {
	if name, ok := strings.CutPrefix(text, optionPrefix); ok {
		text, _ = e.opts[name].(string)
	}
	return text
}

// textPattern returns the regular expression of a condition that has a text.
func (e *env) textPattern(c Cond) *regexp.Regexp {
	if c.textPattern != nil {
		return c.textPattern
	}
	re := e.texts[c.Text]
	if re == nil {
		if e.texts == nil {
			e.texts = map[string]*regexp.Regexp{}
		}
		re = regexp.MustCompile(e.value(c.Text)) // Option.Convert has checked it
		e.texts[c.Text] = re
	}
	return re
}

// run reports the matches of the rule. skipped is told why a match gets no fix
// from a rule that has one; it can be nil.
func (r *Rule) run(pass *env, skipped func(error)) {
	if r.fix != nil {
		x := &replacer{pass: pass, fix: r.fix, skipped: skipped, sources: map[*token.File]*source{}}
		for at := range r.starts(pass.code.inspector, pass.code.calls, pass.opts) {
			r.runAtWithFix(x, at)
		}
		return
	}
	r.runAt(pass, r.starts(pass.code.inspector, pass.code.calls, pass.opts))
}

// runAt reports the matches that start at one of the nodes of starts.
func (r *Rule) runAt(pass *env, starts iter.Seq[inspector.Cursor]) {
	for at := range starts {
		matched := at.Node()
		at := r.subject(at)
		n := at.Node()
		r.pattern.candidates(pass.Fset, matched, nil, false, func(b binding, stmts []ast.Stmt) bool {
			m := &matcher{fset: pass.Fset, b: b}
			if r.accepts(pass, m, at, stmts) {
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
func (r *Rule) accepts(pass *env, m *matcher, at inspector.Cursor, stmts []ast.Stmt) bool {
	n := at.Node()
	for mv, c := range r.Where {
		// A name of has alone is checked on what has matches.
		if slices.Contains(r.pattern.vars, mv) && c.holds(pass, m, m.b.get(mv)) != yes {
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
			if ok && !slices.Contains(r.pattern.vars, mv) && cond.holds(pass, hm, b.get(mv)) != yes {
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

// enclosedBy reports whether a node above at matches c. For a statement
// sequence, at has to be in one of the statements that a match spans, not only
// in the same list.
func enclosedBy(pass *env, c *compiled, at inspector.Cursor) bool {
	child := at
	for a := range at.Enclosing() {
		if a == at {
			continue
		}
		from := child
		child = a
		if c.root != nil {
			if _, ok := c.matchAt(pass.Fset, a.Node(), nil); ok {
				return true
			}
			continue
		}
		switch from.ParentEdgeKind() {
		case edge.BlockStmt_List, edge.CaseClause_Body, edge.CommClause_Body:
			if pass.spannedIn(c, a.Node())[from.Node().(ast.Stmt)] {
				return true
			}
		}
	}
	return false
}

// spannedIn returns the statements of n that the matches of a statement
// sequence span. Like a fix, it goes by the nearest matches: the longest one
// would take in the code between two pairs of Lock and Unlock.
func (e *env) spannedIn(c *compiled, n ast.Node) map[ast.Stmt]bool {
	key := sequenceIn{c, n}
	if spanned, ok := e.spanned[key]; ok {
		return spanned
	}
	spanned := map[ast.Stmt]bool{}
	list, _ := stmtList(n)
	c.nearest(e.Fset, list, func(_ binding, stmts []ast.Stmt) bool {
		// The matches come in the order of their starts, so one that has a
		// statement of this match has those before it too.
		for _, s := range slices.Backward(stmts) {
			if spanned[s] {
				break
			}
			spanned[s] = true
		}
		return false // a match that starts inside this one can end after it
	})
	if e.spanned == nil {
		e.spanned = map[sequenceIn]map[ast.Stmt]bool{}
	}
	e.spanned[key] = spanned
	return spanned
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

// truth is whether a condition holds. It is unknown when a type that the
// condition names does not exist, and then so is that of its not: a rule
// reports nothing about a type that it does not have.
type truth int

const (
	no truth = iota
	unknown
	yes
)

func (c Cond) holds(pass *env, m *matcher, n ast.Node) truth {
	holds := c.check(pass, m, n)
	if holds == no || c.Not == nil {
		return holds
	}
	return min(holds, yes-c.Not.holds(pass, m, n))
}

// check applies the conditions beside not.
func (c Cond) check(pass *env, m *matcher, n ast.Node) truth {
	if n == nil {
		return no
	}
	holds := yes
	expr, _ := n.(ast.Expr)
	var t types.Type
	if expr != nil {
		t = pass.code.info.TypeOf(expr)
	}
	if c.Type != "" {
		if t == nil || !typeIs(t, pass.value(c.Type)) {
			return no
		}
	}
	if c.Implements != nil {
		if t == nil {
			return no
		}
		if iface := pass.types.of(c.Implements); iface == nil {
			holds = pass.missing
		} else if it, ok := iface.Underlying().(*types.Interface); !ok || !types.Implements(t, it) && !types.Implements(types.NewPointer(t), it) {
			return no
		}
	}
	if c.Assignable != nil {
		if t == nil {
			return no
		}
		if to := pass.types.of(c.Assignable); to == nil {
			holds = pass.missing
		} else if !types.AssignableTo(t, to) {
			return no
		}
	}
	if holds == no {
		return no
	}
	if c.Object != nil {
		obj := objectOf(pass.code.info, n)
		if obj == nil {
			return no
		}
		if name := qualified(obj); name == "" || !slices.Contains(c.Object.names(pass.opts), name) {
			return no
		}
	}
	if c.Text != "" && !pass.textPattern(c).MatchString(m.text(n)) {
		return no
	}
	return holds
}

func (o *ObjCond) names(opts map[string]any) []string {
	switch in := o.In.(type) {
	case string:
		list, _ := opts[strings.TrimPrefix(in, optionPrefix)].([]string)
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
	if c.Implements.isQualified() || c.Assignable.isQualified() {
		return true
	}
	return c.Not != nil && c.Not.findsByName()
}

// lookupType resolves a type name: a predeclared name, or pkg.Name for a
// package the linted package imports, directly or not.
func lookupType(pkg *types.Package, name string) types.Type {
	if name == "unsafe.Pointer" { // which the source of unsafe declares otherwise
		return types.Typ[types.UnsafePointer]
	}
	if !strings.Contains(name, ".") {
		if obj := types.Universe.Lookup(name); obj != nil {
			return obj.Type()
		}
		// Another package that the rule is on for can have a variable of the name.
		if obj, ok := pkg.Scope().Lookup(name).(*types.TypeName); ok {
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
// (net/http.Client).Do for a method. It is "" for what a function declares,
// which has none: a package path would give a local the name of what it
// shadows.
func qualified(obj types.Object) string {
	if obj.Pkg() == nil {
		return obj.Name()
	}
	// Fields and methods have no parent scope.
	if scope := obj.Parent(); scope != nil && scope != obj.Pkg().Scope() {
		return ""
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
