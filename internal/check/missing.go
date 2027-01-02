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
	"strings"
)

// missingTypes returns the first use of a type that does not exist in each
// file of u. go/types reports such a type only in the package that names it. In
// a package that uses what was declared with it, go/types records an invalid
// type, or leaves identifiers that depend on it out of types.Info. A constant
// without a value counts too: it comes from such a type, or from C. In a u with
// errors of its own, which can be why a type is invalid, only uses of what
// another package declares count, and only those that cgo failed on if there are
// any.
func missingTypes(fset *token.FileSet, u *Unit) []types.Error {
	type use struct {
		types.Error
		named  bool // it says which package to fix
		cgo    bool // the message says that cgo failed on a package
		offset int
	}
	uses := map[string]use{}
	own := len(u.ParseErrors)+len(u.TypeErrors) > 0 || u.DepErrors
	errs := "type errors"
	if u.DepErrors {
		errs = "errors"
	}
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
			it.Msg = fmt.Sprintf("this package was not analyzed, because %s needs a type that does not exist; fix the %s of %s, or of what it imports", obj.Name(), errs, obj.Pkg().Path())
		}
		if msg := cgoReason(u, obj); msg != "" {
			it.Msg, it.cgo = msg, true
		}
		if own && !it.named {
			return
		}
		first, ok := uses[p.Filename]
		switch {
		case !ok || it.named && !first.named:
		case it.named != first.named:
			return
		case own && it.cgo != first.cgo:
			if first.cgo {
				return
			}
		case it.offset >= first.offset:
			return
		}
		uses[p.Filename] = it
	}
	for _, e := range u.TypeErrors {
		if obj, ok := u.followOn(e); ok && obj != nil {
			found(e.Pos, obj)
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
				if noValue(obj) || invalid(obj.Type(), visited{}) {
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
				if obj, ok := unsized(u.Info, n); ok {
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
	for _, it := range uses {
		u.LostToCgo = u.LostToCgo || it.cgo
	}
	var out []types.Error
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		if own && uses[name].cgo != u.LostToCgo {
			continue
		}
		out = append(out, uses[name].Error)
	}
	return out
}

// noValue reports whether obj is a constant without a value.
func noValue(obj types.Object) bool {
	c, ok := obj.(*types.Const)
	return ok && c.Val().Kind() == constant.Unknown
}

// continues reports whether go/types says with e more about the error before, as where
// the other declaration of a name is.
func continues(e types.Error) bool { return strings.HasPrefix(e.Msg, "\t") }

// omitFollowOns moves the type errors that a type that does not exist can cause
// to u.Omitted. The others say themselves why u is not analyzed.
func (u *Unit) omitFollowOns() {
	all := u.TypeErrors
	u.TypeErrors = nil
	omit := false
	for _, e := range all {
		if !continues(e) {
			_, omit = u.followOn(e)
		}
		if omit {
			u.Omitted = append(u.Omitted, e)
		} else {
			u.TypeErrors = append(u.TypeErrors, e)
		}
	}
	if len(u.TypeErrors)+len(u.ParseErrors) > 0 {
		u.MissingTypes = nil
	}
}

// followOn reports whether e, an error in u, can come from a type that does not
// exist: go/types reports no use of such a type, but it does report a method
// that a struct would have from an embedded one, for example. It returns what
// another package declares with the type, or nil if missingTypes finds its use.
func (u *Unit) followOn(e types.Error) (types.Object, bool) {
	if e.Soft {
		return nil, u.usedAsKey(e.Pos)
	}
	// These are about a name, whatever the types around it.
	if strings.HasPrefix(e.Msg, "undefined: ") || strings.HasPrefix(e.Msg, "could not import ") {
		return nil, false
	}
	// The text of an invalid type, as in the signature of a method.
	named := strings.Contains(e.Msg, "invalid type")
	parts := none
	switch {
	case named:
		parts = everything
	case strings.Contains(e.Msg, "missing method"):
		parts = embedded
	}
	var cause types.Object
	found := named
	look := func(t types.Type) {
		if t == nil || found && cause != nil {
			return
		}
		if parts != none {
			if obj, ok := lacking(u.Types, t, parts, visited{}); ok {
				cause, found = obj, true
			}
		}
		found = found || invalid(t, visited{})
	}
	context := u.context(e.Pos)
	if conv := u.conversion(context, e.Pos); conv != nil && strings.HasPrefix(e.Msg, "cannot convert ") {
		// The other types around it have no part in this.
		if !named {
			parts = fields
		}
		look(u.Info.TypeOf(conv.Fun))
		look(u.Info.TypeOf(conv.Args[0]))
		return cause, found
	}
	for _, n := range context {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Pos() == e.Pos && u.Info.Uses[sel.Sel] == nil {
			parts = embedded
			look(u.Info.TypeOf(sel.X))
			break
		}
		ast.Inspect(n, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BlockStmt:
				return false
			case *ast.Ident:
				// The others, such as a package or a builtin function, have an
				// invalid type in any code.
				switch obj := u.Info.Uses[n].(type) {
				case *types.Var, *types.Const, *types.TypeName, *types.Func:
					found = found || noValue(obj)
					look(obj.Type())
				}
			case *ast.CompositeLit:
				if st := structOf(u.Info.TypeOf(n)); st != nil && len(n.Elts) > 0 {
					if _, keyed := n.Elts[0].(*ast.KeyValueExpr); !keyed {
						look(st)
					}
				}
			}
			if x, ok := n.(ast.Expr); ok {
				if tv := u.Info.Types[x]; !tv.IsBuiltin() {
					look(tv.Type)
				}
			}
			return true
		})
	}
	return cause, found
}

// conversion returns the innermost conversion in context of a value at pos.
func (u *Unit) conversion(context []ast.Node, pos token.Pos) *ast.CallExpr {
	var conv *ast.CallExpr
	for _, n := range context {
		ast.Inspect(n, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 1 && u.Info.Types[call.Fun].IsType() && call.Args[0].Pos() <= pos && pos < call.Args[0].End() {
				conv = call
			}
			return true
		})
	}
	return conv
}

// usedAsKey reports whether the variable or the import at pos, which go/types
// says is not used, has a use that it left out. It does not look at the keys of a
// composite literal of a type that does not exist.
func (u *Unit) usedAsKey(pos token.Pos) bool {
	i := slices.IndexFunc(u.Files, func(f *ast.File) bool { return f.FileStart <= pos && pos < f.FileEnd })
	if i < 0 {
		return false
	}
	name := ""
	for id, obj := range u.Info.Defs {
		if id.Pos() == pos && obj != nil {
			name = id.Name
		}
	}
	for _, spec := range u.Files[i].Imports {
		if obj := u.Info.Implicits[spec]; obj != nil && spec.Pos() == pos {
			name = obj.Name()
		}
	}
	used := false
	ast.Inspect(u.Files[i], func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			ast.Inspect(kv.Key, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				used = used || ok && id.Name == name && u.Info.Uses[id] == nil && u.Info.Defs[id] == nil
				return true
			})
		}
		return true
	})
	return used
}

// context returns the code that an error at pos can come from: the selector
// that it is about, or the parts of the smallest statement or declaration
// around it. It returns nil for an error about a whole block, such as a missing
// return.
func (u *Unit) context(pos token.Pos) []ast.Node {
	i := slices.IndexFunc(u.Files, func(f *ast.File) bool { return f.FileStart <= pos && pos < f.FileEnd })
	if i < 0 {
		return nil
	}
	var context []ast.Node
	var results []*ast.FieldList // of the functions around pos
	ast.Inspect(u.Files[i], func(n ast.Node) bool {
		if n == nil || pos < n.Pos() || n.End() <= pos {
			return false
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			context, results = nil, append(results, n.Type.Results)
		case *ast.FuncLit:
			results = append(results, n.Type.Results)
		case *ast.BlockStmt:
			context = nil
		case *ast.ReturnStmt:
			context = []ast.Node{n}
			if r := results[len(results)-1]; r != nil {
				context = append(context, r)
			}
		case *ast.CaseClause:
			context = nil
			for _, x := range n.List {
				context = append(context, x)
			}
		case ast.Stmt, ast.Spec, *ast.Field:
			context = []ast.Node{n}
		case *ast.SelectorExpr:
			if n.Sel.Pos() == pos && u.Info.Uses[n.Sel] == nil {
				context = []ast.Node{n}
			}
		}
		return true
	})
	return context
}

// parts says which parts of a type lacking looks at.
type parts int

const (
	none       parts = iota
	embedded         // the embedded types, which give it fields and methods
	fields           // those and its own fields
	everything       // those, its methods, and the types that it is composed of
)

// lacking reports whether one of the parts of t, or of what it points to, needs
// a type that does not exist. It returns the outermost type of a package other
// than pkg, or else the field or method.
func lacking(pkg *types.Package, t types.Type, which parts, seen visited) (types.Object, bool) {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	var in types.Object
	n, ok := types.Unalias(t).(*types.Named)
	if ok {
		// A type such as T[P any] struct{ *T[[]P] } has no end of instances.
		if seen[n.Origin()] {
			return nil, false
		}
		seen[n.Origin()] = true
		if n.Obj().Pkg() != pkg {
			in = n.Obj()
		}
	}
	at := func(obj types.Object) (types.Object, bool) {
		if in != nil {
			obj = in
		}
		return obj, true
	}
	if n != nil && which == everything {
		for m := range n.Methods() {
			if invalid(m.Type(), visited{}) {
				return at(m)
			}
		}
	}
	var next []types.Type
	switch t := t.Underlying().(type) {
	case *types.Struct:
		for f := range t.Fields() {
			if (f.Embedded() || which >= fields) && invalid(f.Type(), visited{}) {
				return at(f)
			}
			if f.Embedded() || which == everything {
				next = append(next, f.Type())
			}
		}
	case *types.Interface:
		for m := range t.Methods() {
			if which == everything && invalid(m.Type(), visited{}) {
				return at(m)
			}
		}
	case *types.Signature:
		for _, vars := range []*types.Tuple{t.Params(), t.Results()} {
			for v := range vars.Variables() {
				next = append(next, v.Type())
			}
		}
	case *types.Map:
		next = []types.Type{t.Key(), t.Elem()}
	case interface{ Elem() types.Type }: // a slice, an array or a channel
		next = []types.Type{t.Elem()}
	}
	if _, ok := t.Underlying().(*types.Struct); !ok && which != everything {
		return nil, false
	}
	for _, t := range next {
		if obj, ok := lacking(pkg, t, which, seen); ok {
			return at(obj)
		}
	}
	return nil, false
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
	return fmt.Sprintf("this package was not analyzed, because %s needs %s, on which cgo failed: %v", what, failed.PkgPath, failed.Built().CgoErrors[0])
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
	for _, e := range u.Pkg.Built().CgoErrors {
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

// checkSizes calls check, which type-checks u and gave info, until no constant
// has the size of a type that does not exist. go/types gives such a type a size,
// and with it a wrong value to constants and array lengths, also in the packages
// that import this one. Without a name that exists, the call has no value, and
// what depends on it has an invalid type. It reports whether there is such a call.
func (u *Unit) checkSizes(info *types.Info, check func(record bool) (*types.Package, *types.Info)) bool {
	first := u.TypeErrors
	replaced := map[*ast.Ident]string{}
	for {
		found := false
		for _, f := range u.Files {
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
		if !found {
			break
		}
		// A type can have the size of another one as a length.
		u.Types, info = check(true)
	}
	for fun, name := range replaced {
		fun.Name = name
		info.Uses[fun] = types.Unsafe.Scope().Lookup(name)
	}
	// An error that only the calls without a value cause is false, such as one
	// about the length of an array.
	u.TypeErrors = slices.DeleteFunc(u.TypeErrors, func(e types.Error) bool {
		return !slices.ContainsFunc(first, func(was types.Error) bool { return was.Pos == e.Pos && was.Msg == e.Msg })
	})
	return len(replaced) > 0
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
