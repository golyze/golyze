package rulemod

import (
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/packages"
)

// sharedRule is an analyzer that Analyzers takes from another list.
type sharedRule struct {
	list string // that list, as the value of Analyzers has it
	// name is empty when the source does not show one name for sure.
	name string
	// object is the variable or function that the element is, or empty.
	object string
}

// sharedRules lists the analyzers that Analyzers of a package takes from other
// lists, such as shared.Analyzers. load loads packages by their paths. A list
// that code puts together is left out, since the code can drop some of what it
// names.
func sharedRules(p *packages.Package, pkgs loaded, load func(paths []string) loaded) []sharedRule {
	value := listOf(p)
	if value == nil {
		return nil
	}
	l := &lists{names: names{pkgs: pkgs, load: load}, seen: seenObjects{}}
	l.walk(p, value, "")
	return l.rules
}

type lists struct {
	names names
	seen  seenObjects
	rules []sharedRule
}

// walk follows an expression for a list. from is the list that the value of
// Analyzers names, or empty in that value itself.
func (l *lists) walk(pkg *packages.Package, e ast.Expr, from string) {
	l.names.fetch(pkg, e)
	switch e := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		for _, el := range e.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				el = kv.Value
			}
			l.element(pkg, el, from)
		}
	case *ast.Ident, *ast.SelectorExpr:
		if from == "" {
			from = types.ExprString(e)
		}
		if next, value, _ := l.follow(used(pkg, e)); value != nil {
			l.walk(next, value, from)
		}
	case *ast.CallExpr:
		l.call(pkg, e, from)
	}
}

func (l *lists) call(pkg *packages.Package, e *ast.CallExpr, from string) {
	obj := used(pkg, e.Fun)
	if obj == nil {
		return
	}
	if _, builtin := obj.(*types.Builtin); builtin {
		if obj.Name() != "append" {
			return
		}
		for i, arg := range e.Args {
			if i == 0 || e.Ellipsis.IsValid() {
				l.walk(pkg, arg, from)
			} else {
				l.element(pkg, arg, from)
			}
		}
		return
	}
	if from == "" {
		from = types.ExprString(e)
	}
	next, _, f := l.follow(obj)
	if f == nil || f.Body == nil || len(f.Body.List) != 1 {
		return
	}
	if ret, ok := f.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
		l.walk(next, ret.Results[0], from)
	}
}

// follow returns what declares the object, once.
func (l *lists) follow(obj types.Object) (*packages.Package, ast.Expr, *ast.FuncDecl) {
	if !ofPackage(obj) || l.seen[obj] {
		return nil, nil, nil
	}
	l.seen[obj] = true
	pkg := l.names.pkgs[obj.Pkg().Path()]
	if pkg == nil {
		return nil, nil, nil
	}
	value, f := declaration(pkg, obj.Name())
	return pkg, value, f
}

func (l *lists) element(pkg *packages.Package, e ast.Expr, from string) {
	if from == "" {
		return
	}
	r := sharedRule{list: from}
	n := names{pkgs: l.names.pkgs, load: l.names.load, seen: seenObjects{}}
	if found := n.of(pkg, e); len(found) == 1 {
		r.name = found[0]
	}
	if call, ok := ast.Unparen(e).(*ast.CallExpr); ok && len(call.Args) == 0 {
		e = call.Fun
	}
	if obj := used(pkg, e); ofPackage(obj) {
		r.object = objectID(obj.Pkg().Path(), obj.Name())
	}
	l.rules = append(l.rules, r)
}

func objectID(pkgPath, name string) string { return pkgPath + "." + name }

// used returns what a name, with its package or without, stands for.
func used(pkg *packages.Package, e ast.Expr) types.Object {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return pkg.TypesInfo.Uses[e]
	case *ast.SelectorExpr:
		return pkg.TypesInfo.Uses[e.Sel]
	}
	return nil
}

// ofPackage reports whether a package declares the object outside its functions.
func ofPackage(obj types.Object) bool {
	return obj != nil && obj.Pkg() != nil && obj.Parent() == obj.Pkg().Scope()
}

// declaration returns the initial value of a variable of a package, or the
// function with the name.
func declaration(pkg *packages.Package, name string) (ast.Expr, *ast.FuncDecl) {
	for _, f := range pkg.Syntax {
		for _, decl := range f.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Name.Name == name && decl.Recv == nil {
					return nil, decl
				}
			case *ast.GenDecl:
				if decl.Tok != token.VAR {
					continue
				}
				for _, spec := range decl.Specs {
					v := spec.(*ast.ValueSpec)
					for i, id := range v.Names {
						if id.Name == name && len(v.Values) == len(v.Names) {
							return v.Values[i], nil
						}
					}
				}
			}
		}
	}
	return nil, nil
}
