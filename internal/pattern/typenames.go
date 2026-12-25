package pattern

import (
	"go/token"
	"go/types"
	"maps"
	"slices"
)

// Outside finds the types that a rule names when pkg does not reach one of them
// through its imports.
type Outside interface {
	// Find returns the types of those names that exist, a name without a
	// package being one of pkg. They are of one type check with each other,
	// which can be another one than that of pkg.
	Find(pkg *types.Package, names []string) map[string]types.Type
	// Invalid is told why a type of a rule is none although its names are.
	Invalid(pkg *types.Package, typ, why string)
}

// typeNames resolves the types that the conditions of a rule name, for one
// linted package.
type typeNames struct {
	pkg     *types.Package
	outside Outside
	found   map[*typeExpr]types.Type
	// unresolved are the types that a condition asked for in vain.
	unresolved []string
	// byPath has pkg and the packages it reaches, made when a type of outside
	// needs them. A path can have several: a dependency has empty packages in
	// place of those that its API does not refer to.
	byPath map[string][]*types.Package
}

func newTypeNames(pkg *types.Package, outside Outside) *typeNames {
	return &typeNames{pkg: pkg, outside: outside, found: map[*typeExpr]types.Type{}}
}

// of returns the type that t is in the linted package, or nil.
func (n *typeNames) of(t *typeExpr) types.Type {
	typ, ok := n.found[t]
	if !ok {
		typ = t.resolve(n)
		if typ == nil && !slices.Contains(n.unresolved, t.text) {
			n.unresolved = append(n.unresolved, t.text)
		}
		n.found[t] = typ
	}
	return typ
}

// find looks the names up outside of what pkg reaches. The types are not yet ones
// that those of pkg can be compared with; see adopt.
func (n *typeNames) find(names []string) map[string]types.Type {
	if n.outside == nil {
		return nil
	}
	return n.outside.Find(n.pkg, names)
}

// adopt returns t with the types that pkg reaches in place of those of the
// same name from another type check, which go/types takes for different ones.
// It returns nil when a part of t does not exist there.
func (n *typeNames) adopt(t types.Type) types.Type {
	if t == nil {
		return nil
	}
	a := &adopter{names: n}
	t = types.Unalias(t)
	out := a.typ(t)
	if named, ok := out.(*types.Named); ok && out == t {
		// No value in pkg has the type, but what it consists of can be of
		// types that pkg reaches.
		under := a.typ(named.Underlying())
		if !types.IsInterface(under) {
			under = types.NewNamed(named.Obj(), under, nil)
		}
		out = under
	}
	if a.invalid {
		return nil
	}
	return out
}

// Whole reports whether t is known in all its parts, as the types of a package
// that does not compile may not be.
func Whole(t types.Type) bool {
	return newTypeNames(types.NewPackage("", ""), nil).adopt(t) != nil
}

func (n *typeNames) reached(obj *types.TypeName) types.Type {
	if n.byPath == nil {
		n.byPath = map[string][]*types.Package{}
		seen := map[*types.Package]bool{}
		var visit func(p *types.Package)
		visit = func(p *types.Package) {
			if seen[p] {
				return
			}
			seen[p] = true
			n.byPath[p.Path()] = append(n.byPath[p.Path()], p)
			for _, imp := range p.Imports() {
				visit(imp)
			}
		}
		visit(n.pkg)
	}
	for _, p := range n.byPath[obj.Pkg().Path()] {
		if here, ok := p.Scope().Lookup(obj.Name()).(*types.TypeName); ok {
			return here.Type()
		}
	}
	return nil
}

type adopter struct {
	names   *typeNames
	invalid bool
}

func (a *adopter) typ(t types.Type) types.Type {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		a.invalid = a.invalid || t.Kind() == types.Invalid
	case *types.Named:
		return a.named(t)
	case *types.Pointer:
		return types.NewPointer(a.typ(t.Elem()))
	case *types.Slice:
		return types.NewSlice(a.typ(t.Elem()))
	case *types.Array:
		return types.NewArray(a.typ(t.Elem()), t.Len())
	case *types.Map:
		return types.NewMap(a.typ(t.Key()), a.typ(t.Elem()))
	case *types.Chan:
		return types.NewChan(t.Dir(), a.typ(t.Elem()))
	case *types.Signature:
		return types.NewSignatureType(nil, nil, nil, a.tuple(t.Params()), a.tuple(t.Results()), t.Variadic())
	case *types.Struct:
		fields, tags := make([]*types.Var, t.NumFields()), make([]string, t.NumFields())
		for i := range fields {
			f := t.Field(i)
			fields[i], tags[i] = types.NewField(f.Pos(), f.Pkg(), f.Name(), a.typ(f.Type()), f.Embedded()), t.Tag(i)
		}
		return types.NewStruct(fields, tags)
	case *types.Union:
		terms := make([]*types.Term, t.Len())
		for i := range terms {
			terms[i] = types.NewTerm(t.Term(i).Tilde(), a.typ(t.Term(i).Type()))
		}
		return types.NewUnion(terms)
	case *types.Interface:
		return a.iface(t)
	}
	return t
}

func (a *adopter) tuple(t *types.Tuple) *types.Tuple {
	vars := make([]*types.Var, t.Len())
	for i := range vars {
		v := t.At(i)
		vars[i] = types.NewParam(v.Pos(), v.Pkg(), v.Name(), a.typ(v.Type()))
	}
	return types.NewTuple(vars...)
}

func (a *adopter) named(t *types.Named) types.Type {
	obj := t.Obj()
	if obj.Pkg() == nil {
		return t
	}
	args := make([]types.Type, t.TypeArgs().Len())
	for i := range args {
		args[i] = a.typ(t.TypeArgs().At(i))
	}
	here := a.names.reached(obj)
	switch {
	case here == nil:
		return t
	case len(args) == 0:
		return here
	}
	// t is valid, and some arguments can be of the other type check still.
	if inst, err := types.Instantiate(nil, here, args, false); err == nil {
		return inst
	}
	return t
}

// iface lists all methods of t in the new interface, since an embedded one
// would bring them along with the types of the other check.
func (a *adopter) iface(t *types.Interface) types.Type {
	var methods []*types.Func
	for m := range t.Methods() {
		methods = append(methods, types.NewFunc(token.NoPos, m.Pkg(), m.Name(), a.typ(m.Type()).(*types.Signature)))
	}
	var embedded []types.Type
	var embeds func(t *types.Interface)
	embeds = func(t *types.Interface) {
		for e := range t.EmbeddedTypes() {
			if i, ok := e.Underlying().(*types.Interface); ok && !isComparable(e) {
				embeds(i)
			} else {
				embedded = append(embedded, a.typ(e))
			}
		}
	}
	embeds(t)
	return types.NewInterfaceType(methods, embedded).Complete()
}

func isComparable(t types.Type) bool {
	return types.Unalias(t) == types.Universe.Lookup("comparable").Type()
}

// TypeNames lists the names of types in the implements and assignable-to
// conditions of the rule, without the predeclared ones.
func (r *Rule) TypeNames() []string {
	names := map[string]bool{}
	var walk func(c Cond)
	walk = func(c Cond) {
		for _, t := range []*typeExpr{c.Implements, c.Assignable} {
			if t != nil {
				for _, name := range t.names() {
					names[name] = true
				}
			}
		}
		if c.Not != nil {
			walk(*c.Not)
		}
	}
	for _, c := range r.Where {
		walk(c)
	}
	return slices.Sorted(maps.Keys(names))
}
