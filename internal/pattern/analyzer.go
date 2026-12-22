package pattern

import (
	"fmt"
	"go/ast"
	"go/types"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// Analyzer runs the rule with resolved options.
func (r *Rule) Analyzer(opts func() map[string]any) *analysis.Analyzer {
	a := &analysis.Analyzer{
		Name:     "local/" + r.Name,
		Doc:      r.Message,
		Requires: []*analysis.Analyzer{inspect.Analyzer},
	}
	a.Run = func(pass *analysis.Pass) (any, error) {
		r.run(pass, opts())
		return nil, nil
	}
	return a
}

func (r *Rule) run(pass *analysis.Pass, opts map[string]any) {
	ins := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	var filter []ast.Node
	if root := r.pattern.subscribe(); root != nil {
		filter = []ast.Node{root}
	}
	ins.WithStack(filter, func(n ast.Node, push bool, stack []ast.Node) bool {
		if !push {
			return true
		}
		b, ok := r.pattern.matchAt(pass.Fset, n)
		if !ok {
			return true
		}
		m := &matcher{fset: pass.Fset, b: b}
		for mv, c := range r.Where {
			n, _ := b.get(mv)
			if !c.holds(pass, m, n, opts) {
				return true
			}
		}
		ancestors := stack[:len(stack)-1]
		for _, in := range r.inside {
			if !anyMatch(pass, in, ancestors) {
				return true
			}
		}
		for _, out := range r.outside {
			if anyMatch(pass, out, ancestors) {
				return true
			}
		}
		pass.Report(analysis.Diagnostic{Pos: n.Pos(), End: n.End(), Message: r.message(m, b)})
		return true
	})
}

func anyMatch(pass *analysis.Pass, c *compiled, nodes []ast.Node) bool {
	for _, a := range nodes {
		if _, ok := c.matchAt(pass.Fset, a); ok {
			return true
		}
	}
	return false
}

var ref = regexp.MustCompile(`\{([A-Za-z_][A-Za-z0-9_]*)\}`)

func (r *Rule) message(m *matcher, b binding) string {
	return ref.ReplaceAllStringFunc(r.Message, func(s string) string {
		name := s[1 : len(s)-1]
		if n, ok := b.get(name); ok {
			return m.text(n)
		}
		return s
	})
}

func (c Cond) holds(pass *analysis.Pass, m *matcher, n ast.Node, opts map[string]any) bool {
	ok := c.check(pass, m, n, opts)
	if c.Not != nil && c.Not.check(pass, m, n, opts) {
		return false
	}
	return ok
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
		if t == nil || !ok || !(types.Implements(t, it) || types.Implements(types.NewPointer(t), it)) {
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

// typeIs compares a type with a type written by package path or by package
// name: net/http.Header and http.Header both name http.Header.
func typeIs(t types.Type, want string) bool {
	byPath := types.TypeString(t, func(p *types.Package) string { return p.Path() })
	byName := types.TypeString(t, func(p *types.Package) string { return p.Name() })
	return want == byPath || want == byName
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
