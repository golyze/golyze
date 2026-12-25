package check

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"slices"
)

// missingTypes returns the first use of a type that does not exist in each
// file of u. go/types reports such a type only in the package that names it. In
// a package that uses what was declared with it, go/types records an invalid
// type, or leaves identifiers that depend on it out of types.Info. When cgo
// failed on a package that u imports, a constant without a value counts too: its
// value comes from C. In a u with errors of its own, or with an import that does
// not parse, which can be why a type is invalid, only uses of what needs such a
// package count.
func missingTypes(fset *token.FileSet, u *Unit) []types.Error {
	type use struct {
		types.Error
		named  bool // it says which package to fix
		cgo    bool // the message says that cgo failed on a package
		offset int
	}
	uses := map[string]use{}
	onlyCgo := len(u.ParseErrors)+len(u.TypeErrors) > 0 || u.DepErrors
	found := func(pos token.Pos, obj types.Object) {
		// The interface that go/types makes around the constraint in
		// `[P ~[]T]` has no position. The constraint itself has one.
		if !pos.IsValid() {
			return
		}
		p := fset.PositionFor(pos, false)
		it := use{Error: types.Error{Fset: fset, Pos: pos}, offset: p.Offset}
		it.Msg = "this package was not analyzed, because it uses a type that does not exist; fix the type errors of the packages it imports"
		if obj != nil && (obj.Pkg() == nil || obj.Pkg() == u.Types) {
			obj = nil
		}
		if obj != nil {
			it.named = true
			it.Msg = fmt.Sprintf("this package was not analyzed, because %s needs a type that does not exist; fix the type errors of %s, or of what it imports", obj.Name(), obj.Pkg().Path())
		}
		if msg := cgoReason(u, obj); msg != "" {
			it.Msg, it.cgo = msg, true
		}
		if onlyCgo && (!it.cgo || !it.named) {
			return
		}
		first, ok := uses[p.Filename]
		if !ok || it.named && !first.named || it.named == first.named && it.offset < first.offset {
			uses[p.Filename] = it
		}
	}

	for x, tv := range u.Info.Types {
		// The name of a builtin function has an invalid type in any code.
		if !tv.IsBuiltin() && invalid(tv.Type, visited{}) {
			found(x.Pos(), nil)
		}
	}
	for _, objs := range []map[*ast.Ident]types.Object{u.Info.Defs, u.Info.Uses} {
		for id, obj := range objs {
			switch obj.(type) {
			case *types.Var, *types.Const, *types.TypeName, *types.Func:
				c, _ := obj.(*types.Const)
				if invalid(obj.Type(), visited{}) || u.DepCgoErrors && c != nil && c.Val().Kind() == constant.Unknown {
					found(id.Pos(), obj)
				}
			}
		}
	}
	for _, f := range u.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BlockStmt:
				// Below ModeFull the check skips function bodies.
				return u.Mode == ModeFull
			case *ast.CompositeLit:
				// go/types records no use of the fields that values without
				// keys set.
				st := structOf(u.Info.TypeOf(n))
				for i, e := range n.Elts {
					if _, keyed := e.(*ast.KeyValueExpr); st == nil || keyed || i >= st.NumFields() {
						break
					}
					if invalid(st.Field(i).Type(), visited{}) {
						found(e.Pos(), st.Field(i))
					}
				}
			case *ast.CallExpr:
				if obj, ok := unsized(u.Info, n); u.DepCgoErrors && ok {
					found(n.Pos(), obj)
				}
			case *ast.Ident:
				_, def := u.Info.Defs[n]
				_, use := u.Info.Uses[n]
				// go/types leaves out the label `_`.
				if !def && !use && n.Name != "_" {
					found(n.Pos(), nil)
				}
			}
			return true
		})
	}
	var out []types.Error
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		out = append(out, uses[name].Error)
		u.LostToCgo = u.LostToCgo || uses[name].cgo
	}
	return out
}

// cgoReason says why u was not analyzed when it needs a package on which cgo
// failed: the one of obj, which u uses, or one that this imports. Without an
// obj from another package, any that u imports counts.
func cgoReason(u *Unit, obj types.Object) string {
	from, what := u.Pkg, "it"
	if obj != nil {
		from, what = u.Pkg.Dependency(obj.Pkg().Path()), obj.Name()
	}
	if !u.DepCgoErrors || from == nil {
		return ""
	}
	failed := from.CgoFailure()
	if failed == nil {
		return ""
	}
	return fmt.Sprintf("this package was not analyzed, because %s needs %s, on which cgo failed: %v", what, failed.PkgPath, failed.CgoErrors[0])
}

// cgoErrors returns why cgo failed on u, whose files are parsed as written.
// What names no place in one of them is at the first import of "C".
func cgoErrors(fset *token.FileSet, u *Unit) []types.Error {
	files := map[string]*token.File{}
	fallback := token.NoPos
	for _, f := range u.Files {
		tf := fset.File(f.Package)
		files[filepath.Base(tf.Name())] = tf
		for _, spec := range f.Imports {
			if spec.Path.Value == `"C"` && !fallback.IsValid() {
				fallback = spec.Pos()
			}
		}
	}
	var out []types.Error
	for _, e := range u.Pkg.CgoErrors {
		pos, msg := fallback, "cgo: "+e.Msg
		if tf := files[e.File]; tf != nil && e.Line >= 1 && e.Line <= tf.LineCount() {
			// The column can be past the end of the line: cgo gives the
			// compiler other text than the file has.
			end := tf.Pos(tf.Size())
			if e.Line < tf.LineCount() {
				end = tf.LineStart(e.Line+1) - 1
			}
			pos = min(tf.LineStart(e.Line)+token.Pos(max(e.Column-1, 0)), end)
		} else {
			msg = "cgo: " + e.Error()
		}
		out = append(out, types.Error{Fset: fset, Pos: pos, Msg: msg})
	}
	return out
}

// structOf returns the struct that t is or points to, or nil.
func structOf(t types.Type) *types.Struct {
	if t == nil {
		return nil
	}
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	st, _ := t.Underlying().(*types.Struct)
	return st
}

// unknownSize takes the place of the name of a function of unsafe in a call
// that unsized reports. It is no valid name, so that go/types reports no error
// about it.
const unknownSize = "unknown size"

// checkSizes calls check, which type-checks files, until no constant has the
// size of a type that does not exist. go/types gives such a type a size, and
// with it a wrong value to constants and array lengths, also in the packages
// that import this one. Without a name that exists, the call has no value, and
// what depends on it has an invalid type.
func checkSizes(files []*ast.File, check func() (*types.Package, *types.Info)) *types.Package {
	replaced := map[*ast.Ident]string{}
	for {
		pkg, info := check()
		found := false
		for _, f := range files {
			ast.Inspect(f, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if _, ok := unsized(info, call); ok {
						fun := funcName(call)
						replaced[fun], fun.Name, found = fun.Name, unknownSize, true
					}
				}
				return true
			})
		}
		if found {
			continue // a type can have the size of another one as a length
		}
		for fun, name := range replaced {
			fun.Name = name
			info.Uses[fun] = types.Unsafe.Scope().Lookup(name)
		}
		return pkg
	}
}

// funcName returns the name of the function that call calls, or nil.
func funcName(call *ast.CallExpr) *ast.Ident {
	switch fun := ast.Unparen(call.Fun).(type) {
	case *ast.Ident: // of an import with a dot
		return fun
	case *ast.SelectorExpr:
		return fun.Sel
	}
	return nil
}

// unsized reports whether a call of a function of unsafe, such as Sizeof, has a
// wrong value, because it is about a type with a field of a type that does not
// exist. It returns the innermost named type with such a field, or nil.
func unsized(info *types.Info, call *ast.CallExpr) (types.Object, bool) {
	fun := funcName(call)
	if fun == nil || len(call.Args) != 1 {
		return nil, false
	}
	b, ok := info.Uses[fun].(*types.Builtin)
	if !ok {
		return nil, false
	}
	arg := ast.Unparen(call.Args[0])
	switch b.Name() {
	case "Sizeof", "Alignof":
	case "Offsetof":
		if field, ok := arg.(*ast.SelectorExpr); ok {
			arg = field.X
		}
	default:
		return nil, false
	}
	t := info.TypeOf(arg)
	if t == nil {
		return nil, false
	}
	if p, ok := t.Underlying().(*types.Pointer); ok && b.Name() == "Offsetof" {
		t = p.Elem()
	}
	return holdsMissing(t, nil, visited{})
}

// holdsMissing reports whether the memory of t holds a value of a type that does
// not exist. It returns the innermost named type that does, or else in.
func holdsMissing(t types.Type, in types.Object, seen visited) (types.Object, bool) {
	if n, ok := types.Unalias(t).(*types.Named); ok {
		if seen[n] { // code with errors can have a struct that holds itself
			return nil, false
		}
		seen[n] = true
		in = n.Obj()
	}
	switch t := t.Underlying().(type) {
	case *types.Basic:
		if t.Kind() == types.Invalid {
			return in, true
		}
	case *types.Array:
		return holdsMissing(t.Elem(), in, seen)
	case *types.Struct:
		for f := range t.Fields() {
			if obj, ok := holdsMissing(f.Type(), in, seen); ok {
				return obj, true
			}
		}
	}
	return nil, false
}

// visited holds what a call of invalid looked at and can meet again: type
// parameters, and named types without their type arguments. With them, a
// type such as T[P any] []T[*P] would never end.
type visited map[types.Type]bool

// invalid reports whether t is, or is composed of, a type that does not
// exist. The fields of a named struct and the methods of a named interface
// do not count: a package can use such a type without the broken one, and
// missingTypes finds each field and method that it uses.
func invalid(t types.Type, seen visited) bool {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return t.Kind() == types.Invalid
	case *types.Named:
		for arg := range t.TypeArgs().Types() {
			if invalid(arg, seen) {
				return true
			}
		}
		origin := t.Origin()
		if seen[origin] {
			return false
		}
		seen[origin] = true
		switch under := origin.Underlying().(type) {
		case *types.Struct:
		case *types.Interface:
			// These decide what a type parameter can do. go/types ignores
			// one that does not exist.
			for e := range under.EmbeddedTypes() {
				if invalid(e, seen) {
					return true
				}
			}
		default:
			return invalid(under, seen)
		}
	case *types.TypeParam:
		if seen[t] {
			return false
		}
		seen[t] = true
		return invalid(t.Constraint(), seen)
	case *types.Pointer:
		return invalid(t.Elem(), seen)
	case *types.Slice:
		return invalid(t.Elem(), seen)
	case *types.Array:
		return invalid(t.Elem(), seen)
	case *types.Chan:
		return invalid(t.Elem(), seen)
	case *types.Map:
		return invalid(t.Key(), seen) || invalid(t.Elem(), seen)
	case *types.Signature:
		return invalid(t.Params(), seen) || invalid(t.Results(), seen)
	case *types.Tuple:
		for v := range t.Variables() {
			if invalid(v.Type(), seen) {
				return true
			}
		}
	case *types.Struct:
		for f := range t.Fields() {
			if invalid(f.Type(), seen) {
				return true
			}
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			if invalid(m.Type(), seen) {
				return true
			}
		}
		for e := range t.EmbeddedTypes() {
			if invalid(e, seen) {
				return true
			}
		}
	case *types.Union:
		for term := range t.Terms() {
			if invalid(term.Type(), seen) {
				return true
			}
		}
	}
	return false
}
