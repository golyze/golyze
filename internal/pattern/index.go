package pattern

import (
	"cmp"
	"go/ast"
	"iter"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// callIndex holds, under the last name of each function a package calls
// (Now for time.Now, Lock for mu.Lock), where a pattern that names the
// function can match: the call, a statement made of the call, and the block
// that statement is directly in. The nodes of a name are in source order.
//
// All rules share the index, so that a rule costs the calls of its function
// and not a walk that matches every call of the package.
type callIndex map[string][]inspector.Cursor

var indexAnalyzer = &analysis.Analyzer{
	Name:       "patterncalls",
	Doc:        "index calls by function name for pattern rules",
	Requires:   []*analysis.Analyzer{inspect.Analyzer},
	ResultType: reflect.TypeFor[callIndex](),
	Run: func(pass *analysis.Pass) (any, error) {
		return newCallIndex(pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)), nil
	},
}

func newCallIndex(ins *inspector.Inspector) callIndex {
	index := callIndex{}
	add := func(n ast.Node, at inspector.Cursor) {
		call := callOf(n)
		if call == nil {
			return
		}
		name := lastName(call.Fun)
		if l := index[name]; name != "" && (len(l) == 0 || l[len(l)-1] != at) {
			index[name] = append(l, at)
		}
	}
	for c := range ins.Root().Preorder((*ast.CallExpr)(nil), (*ast.DeferStmt)(nil), (*ast.GoStmt)(nil), (*ast.AssignStmt)(nil), (*ast.BlockStmt)(nil)) {
		if block, ok := c.Node().(*ast.BlockStmt); ok {
			for _, s := range block.List {
				add(s, c)
			}
			continue
		}
		add(c.Node(), c)
	}
	return index
}

// callOf returns the call that n is, or that n as a statement is made of. If
// it returns one for a pattern, it does for every node the pattern matches.
func callOf(n ast.Node) *ast.CallExpr {
	switch n := n.(type) {
	case *ast.CallExpr:
		return n
	case *ast.ExprStmt:
		return callOf(n.X)
	case *ast.DeferStmt:
		return n.Call
	case *ast.GoStmt:
		return n.Call
	case *ast.AssignStmt:
		if len(n.Rhs) == 1 {
			return callOf(n.Rhs[0])
		}
	}
	return nil
}

// lastName returns the name of the identifier whose object objectOf takes
// for fun, or "".
func lastName(fun ast.Expr) string {
	switch fun := fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	case *ast.IndexExpr:
		return lastName(fun.X)
	case *ast.IndexListExpr:
		return lastName(fun.X)
	case *ast.ParenExpr:
		return lastName(fun.X)
	}
	return ""
}

// calledNames returns the last names a function can have that a match of the
// pattern node p calls, as p writes it or as the object condition on its
// metavariable lists it. It is not ok when any function will do.
func (r *Rule) calledNames(p ast.Node, opts map[string]any) (names []string, ok bool) {
	call := callOf(p)
	if call == nil {
		return nil, false
	}
	name := lastName(call.Fun)
	if name == "" {
		return nil, false
	}
	mv, isVar := strings.CutPrefix(name, varPrefix)
	if !isVar {
		return []string{name}, true
	}
	object := r.Where[mv].Object
	if object == nil {
		return nil, false
	}
	for _, q := range object.names(opts) {
		names = append(names, q[strings.LastIndex(q, ".")+1:])
	}
	return names, true
}

// starts returns the nodes where the rule's pattern can match, in source
// order: the nodes the index has for the rarest of the functions the pattern
// calls, or every node of the pattern's type when it names none.
func (r *Rule) starts(ins *inspector.Inspector, index callIndex, opts map[string]any) iter.Seq[inspector.Cursor] {
	parts := []ast.Node{r.pattern.root}
	if r.pattern.root == nil {
		parts = parts[:0]
		for _, s := range r.pattern.list {
			parts = append(parts, s)
		}
	}
	var rarest []inspector.Cursor
	named := false
	for _, p := range parts {
		names, ok := r.calledNames(p, opts)
		if !ok {
			continue
		}
		var at []inspector.Cursor
		for _, name := range names {
			at = append(at, index[name]...)
		}
		if !named || len(at) < len(rarest) {
			rarest, named = at, true
		}
	}
	if !named {
		return r.allStarts(ins)
	}
	slices.SortFunc(rarest, func(a, b inspector.Cursor) int { return cmp.Compare(a.Index(), b.Index()) })
	return slices.Values(slices.Compact(rarest))
}

// allStarts returns every node of the type the rule's pattern starts at.
func (r *Rule) allStarts(ins *inspector.Inspector) iter.Seq[inspector.Cursor] {
	if root := r.pattern.subscribe(); root != nil {
		return ins.Root().Preorder(root)
	}
	return ins.Root().Preorder()
}
