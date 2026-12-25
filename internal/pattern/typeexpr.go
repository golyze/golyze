package pattern

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// typeExpr is a type that implements or assignable-to names: a name alone, or
// a type written with names, as in *net/http.Request.
type typeExpr struct {
	name string
	// expr is the type when it is not a name alone. It has placeholder(i) for
	// qualified[i], since a name with an import path is not a Go expression.
	expr      ast.Expr
	qualified []string
}

// qualifiedName takes no two dots in a row: in func(a...io.Reader) they are not
// part of a name.
const qualifiedName = `[\pL\pN_][\pL\pN_~+-]*(?:(?:\.|/\.?)[\pL\pN_~+-]+)*\.[\pL_][\pL\pN_]*`

// Compiled when a rule first needs them: at start-up they would add 0.3ms to
// every run, some percent of one on an unchanged repository.
var (
	nameAlone = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile(`^(?:` + qualifiedName + `|[\pL_][\pL\pN_]*)$`)
	})
	// nameInType also finds strings, the tags of struct fields, so that the
	// names in them are left alone.
	nameInType = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`|" + qualifiedName)
	})
)

func placeholder(i int) string { return fmt.Sprintf("golyze_type%d", i) }

// parseType reads a type, or returns nil for what is none in any package.
// Whether the names in it exist is only known in a run.
func parseType(text string) *typeExpr {
	text = strings.TrimSpace(text)
	if nameAlone().MatchString(text) {
		if token.IsKeyword(text[strings.LastIndex(text, ".")+1:]) {
			return nil
		}
		return &typeExpr{name: text}
	}
	t := &typeExpr{}
	src := nameInType().ReplaceAllStringFunc(text, func(s string) string {
		if s[0] == '"' || s[0] == '`' {
			return s
		}
		t.qualified = append(t.qualified, s)
		return placeholder(len(t.qualified) - 1)
	})
	var err error
	if t.expr, err = parser.ParseExpr(src); err != nil || !isType(t.expr) {
		return nil
	}
	// The parser reads the rest of net//http.Request as a comment.
	if int(t.expr.End()) <= len(src) {
		return nil
	}
	// A type of predeclared names alone is the same in every package.
	if len(t.qualified) == 0 && len(t.unqualified()) == 0 && t.resolve(types.NewPackage("p", "p")) == nil {
		return nil
	}
	return t
}

// isType reports whether each of exprs is written as a type. It takes any
// interface, and no struct with an embedded field, whose name a placeholder
// would change.
func isType(exprs ...ast.Expr) bool {
	for _, e := range exprs {
		ok := false
		switch e := e.(type) {
		case *ast.Ident:
			obj := types.Universe.Lookup(e.Name)
			_, ok = obj.(*types.TypeName)
			ok = ok || obj == nil
		case *ast.InterfaceType:
			ok = true
		case *ast.ParenExpr:
			ok = isType(e.X)
		case *ast.StarExpr:
			ok = isType(e.X)
		case *ast.ArrayType:
			length, isLit := e.Len.(*ast.BasicLit)
			ok = (e.Len == nil || isLit && length.Kind == token.INT) && isType(e.Elt)
		case *ast.MapType:
			ok = isType(e.Key, e.Value)
		case *ast.ChanType:
			ok = isType(e.Value)
		case *ast.IndexExpr:
			ok = isType(e.X, e.Index)
		case *ast.IndexListExpr:
			ok = isType(e.X) && isType(e.Indices...)
		case *ast.FuncType:
			ok = !slices.ContainsFunc(slices.Concat(e.Params.List, results(e)), func(f *ast.Field) bool {
				if variadic, isVariadic := f.Type.(*ast.Ellipsis); isVariadic {
					return !isType(variadic.Elt)
				}
				return !isType(f.Type)
			})
		case *ast.StructType:
			ok = !slices.ContainsFunc(e.Fields.List, func(f *ast.Field) bool { return f.Names == nil || !isType(f.Type) })
		}
		if !ok {
			return false
		}
	}
	return true
}

func results(f *ast.FuncType) []*ast.Field {
	if f.Results == nil {
		return nil
	}
	return f.Results.List
}

// canBeInterface reports whether t can be an interface in some package.
func (t *typeExpr) canBeInterface() bool {
	name := t.name
	switch e := ast.Unparen(t.expr).(type) {
	case nil:
	case *ast.Ident:
		name = e.Name
	case *ast.InterfaceType, *ast.IndexExpr, *ast.IndexListExpr:
		return true
	default:
		return false
	}
	obj := types.Universe.Lookup(name)
	return obj == nil || types.IsInterface(obj.Type())
}

// isQualified reports whether t has a name with a package. t can be nil.
func (t *typeExpr) isQualified() bool {
	return t != nil && (len(t.qualified) > 0 || strings.Contains(t.name, "."))
}

// unqualified lists the names of t that can be types of the linted package.
// Those of fields and parameters are among them.
func (t *typeExpr) unqualified() []string {
	var out []string
	ast.Inspect(t.expr, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && types.Universe.Lookup(id.Name) == nil && !strings.HasPrefix(id.Name, "golyze_type") {
			out = append(out, id.Name)
		}
		return true
	})
	return out
}

// resolve returns the type that t is in the linted package, or nil.
func (t *typeExpr) resolve(pkg *types.Package) types.Type {
	if t.expr == nil {
		return lookupType(pkg, t.name)
	}
	// The type is checked in a package that has the names, under the path of
	// pkg, which is part of the identity of an unexported field or method.
	in := types.NewPackage(pkg.Path(), pkg.Name())
	for i, name := range t.qualified {
		typ := lookupType(pkg, name)
		if typ == nil {
			return nil
		}
		in.Scope().Insert(types.NewTypeName(token.NoPos, in, placeholder(i), typ))
	}
	for _, name := range t.unqualified() {
		if obj, ok := pkg.Scope().Lookup(name).(*types.TypeName); ok {
			in.Scope().Insert(types.NewTypeName(token.NoPos, in, name, obj.Type()))
		}
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	if err := types.CheckExpr(token.NewFileSet(), in, token.NoPos, t.expr, info); err != nil {
		return nil
	}
	return info.Types[t.expr].Type
}
