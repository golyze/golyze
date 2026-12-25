package rulescan

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/tools/go/types/typeutil"
)

// flows says from which constants of the rules a string comes, without the
// order of what runs.
//
// Each place that can hold strings has a class, with the strings that can be
// there. A string that goes from one place to another is an edge between their
// classes. Two places that can share a container, or a pointer, have the same
// class, since a write through one is seen through the other. All that one
// container holds is together, and so is all that a type of the rules, a field
// or a type of function holds, whichever value it is.
//
// What it does not know makes a class unknown, and so all that takes from it.
type flows struct {
	p     *program
	exprs map[ast.Expr]*class
	vars  map[types.Object]*class // variables, parameters, results and fields
	named map[types.Object]*class // see typeClass
	// loose are the fields of struct types without a name, by theirs: two
	// identical types have different fields.
	loose map[string]*class
	// fields are those of the package-level struct types of the rules.
	fields  map[types.Object]bool
	sigs    typeutil.Map // *types.Signature → *signature
	escaped map[*signature]bool
	// made are the values that the rules make of a type parameter, which can
	// stand for each type with a name.
	made []*class
	// opened are the types whose fields something unknown can have set.
	opened map[types.Type]bool
}

// class is a set of strings. Its zero value is empty.
type class struct {
	parent  *class // the class it was united with
	from    []*class
	names   []string
	unknown bool
}

// signature has the classes of the parameters and results of all functions of
// a type that are used as values.
type signature struct {
	params, results []*class
}

func (c *class) root() *class {
	for c.parent != nil {
		c = c.parent
	}
	return c
}

func unite(a, b *class) {
	if a, b = a.root(), b.root(); a == b {
		return
	}
	b.parent = a
	a.from = append(a.from, b.from...)
	a.names = append(a.names, b.names...)
	a.unknown = a.unknown || b.unknown
	b.from, b.names = nil, nil
}

func (c *class) take(src *class) {
	c = c.root()
	c.from = append(c.from, src)
}

func (c *class) lose() { c.root().unknown = true }

func lost() *class { return &class{unknown: true} }

// substrings are the functions of package strings that return only parts of
// the strings that they are given.
var substrings = set("Split", "SplitN", "SplitAfter", "SplitAfterN", "SplitSeq", "SplitAfterSeq", "Fields", "FieldsSeq", "Lines", "Clone",
	"TrimSpace", "Trim", "TrimLeft", "TrimRight", "TrimPrefix", "TrimSuffix", "Cut", "CutPrefix", "CutSuffix")

// mixers are the packages whose functions move what they are given between
// their arguments, what they call and their results, and add nothing.
var mixers = set("cmp", "maps", "slices")

// reads reports whether fn, which is not scanned, leaves the strings in what
// it is given as they are.
func reads(fn *types.Func) bool {
	if fn.Pkg() == nil {
		return true // error.Error
	}
	switch path := fn.Pkg().Path(); path {
	case "fmt":
		return !strings.Contains(strings.ToLower(fn.Name()), "scan")
	case "bytes", "context", "errors", "go/ast", "go/constant", "go/format", "go/parser", "go/printer", "go/token", "go/types", "io", "log", "math", "os",
		"path", "path/filepath", "regexp", "sort", "strconv", "strings", "sync", "time", "unicode", "unicode/utf8":
		return true
	default:
		return harmlessTools[path]
	}
}

func newFlows(p *program) *flows {
	f := &flows{p: p, exprs: map[ast.Expr]*class{}, vars: map[types.Object]*class{}, named: map[types.Object]*class{}, loose: map[string]*class{},
		fields: map[types.Object]bool{}, escaped: map[*signature]bool{}, opened: map[types.Type]bool{}}
	for obj := range p.decls {
		if tn, ok := obj.(*types.TypeName); ok {
			if st, ok := tn.Type().Underlying().(*types.Struct); ok {
				for v := range st.Fields() {
					f.fields[v] = true
				}
			}
		}
	}
	for _, r := range p.regions {
		f.region(r)
	}
	f.generics()
	for _, m := range f.made {
		for _, c := range f.named {
			c.take(m)
		}
	}
	return f
}

// constants returns the string constants that e can come from, itself or as a
// part of one of them, and false when it can come from anything else.
func (f *flows) constants(info *types.Info, e ast.Expr) ([]string, bool) {
	found, seen := map[string]bool{}, map[*class]bool{}
	var visit func(c *class) bool
	visit = func(c *class) bool {
		if c = c.root(); seen[c] {
			return true
		}
		seen[c] = true
		for _, n := range c.names {
			found[n] = true
		}
		return !c.unknown && !slices.ContainsFunc(c.from, func(src *class) bool { return !visit(src) })
	}
	c := f.of(info, e)
	if c == nil || !visit(c) {
		return nil, false
	}
	return slices.Sorted(maps.Keys(found)), true
}

// holds reports whether a place of type t has strings of its own: those that
// neither a field nor a type of function has.
func holds(t types.Type) bool { return holdsIn(t, map[types.Type]bool{}) }

func holdsIn(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return true
	}
	t = types.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	if _, ok := t.(*types.TypeParam); ok {
		return true
	}
	switch t := t.Underlying().(type) {
	case *types.Basic:
		return t.Info()&types.IsString != 0 || t.Kind() == types.Invalid || t.Kind() == types.UntypedNil
	case *types.Interface:
		// Only types with a name have methods, and theirs have a class.
		return t.NumMethods() == 0
	case *types.Struct, *types.Signature:
		return false
	case *types.Map:
		return holdsIn(t.Key(), seen) || holdsIn(t.Elem(), seen)
	case interface{ Elem() types.Type }: // pointers, slices, arrays and channels
		return holdsIn(t.Elem(), seen)
	}
	return true
}

// fixed reports whether a value of type t is a string, which nothing changes.
func fixed(t types.Type) bool {
	if t == nil {
		return false
	}
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsString != 0
}

// flow has what is in src, of type st, go to dst, of type dt.
func (f *flows) flow(dst *class, dt types.Type, src *class, st types.Type) {
	f.convert(dt, st)
	if dst == nil || src == nil {
		return
	}
	if fixed(dt) || fixed(st) {
		dst.take(src)
	} else {
		unite(dst, src)
	}
}

// convert unites the fields of two struct types when a value, or what it
// points to, goes from the one to the other.
func (f *flows) convert(a, b types.Type) {
	if a == nil || b == nil {
		return
	}
	x, y := structOf(a), structOf(b)
	if x == nil || y == nil || x == y || x.NumFields() != y.NumFields() {
		return
	}
	for i := range x.NumFields() {
		if v, w := x.Field(i), y.Field(i); origin(v) != origin(w) {
			if c, d := f.variable(v), f.variable(w); c != nil && d != nil {
				unite(c, d)
			}
		}
	}
}

func structOf(t types.Type) *types.Struct {
	t = core(t)
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = core(p.Elem())
	}
	st, _ := t.Underlying().(*types.Struct)
	return st
}

// typed connects the class c of a place of type t with those of the types with
// a name that t is made of.
func (f *flows) typed(c *class, t types.Type) *class {
	if t == nil {
		return c
	}
	if fixed(t) {
		if n, ok := types.Unalias(t).(*types.Named); ok {
			f.typeClass(n).take(c)
		}
		return c
	}
	seen := map[types.Type]bool{}
	var visit func(t types.Type)
	visit = func(t types.Type) {
		t = types.Unalias(t)
		if seen[t] {
			return
		}
		seen[t] = true
		if n, ok := t.(*types.Named); ok && holds(n) {
			unite(f.typeClass(n), c)
		}
		if _, ok := t.(*types.TypeParam); ok {
			return
		}
		switch t := t.Underlying().(type) {
		case *types.Map:
			visit(t.Key())
			visit(t.Elem())
		case interface{ Elem() types.Type }:
			visit(t.Elem())
		}
	}
	visit(t)
	return c
}

// typeClass is the class of all values of a type with a name that is no
// struct: a method can get one through an interface.
func (f *flows) typeClass(n *types.Named) *class {
	obj := n.Origin().Obj()
	c := f.named[obj]
	if c == nil {
		c = &class{unknown: !f.p.packages[obj.Pkg()]}
		f.named[obj] = c
	}
	return c
}

// variable is the class of a variable, a parameter, a result or a field, or
// nil when it holds no strings of its own.
func (f *flows) variable(v *types.Var) *class {
	v = v.Origin()
	if !holds(v.Type()) {
		return nil
	}
	if c := f.vars[v]; c != nil {
		return c
	}
	if !f.p.packages[v.Pkg()] || f.p.embeds[v] {
		return lost()
	}
	c := &class{}
	if v.IsField() && !f.fields[v] {
		if l := f.loose[v.Name()]; l != nil {
			c = l
		}
		f.loose[v.Name()] = c
	}
	f.vars[v] = c
	return f.typed(c, v.Type())
}

// of is the class of the value of e, or nil when it holds no strings of its
// own.
func (f *flows) of(info *types.Info, e ast.Expr) *class {
	e = ast.Unparen(e)
	t := info.TypeOf(e)
	if _, ok := t.(*types.Tuple); ok || !holds(t) {
		return nil
	}
	if c := f.exprs[e]; c != nil {
		return c
	}
	c := f.value(info, e)
	if c == nil {
		c = lost()
	}
	c = f.typed(c, t)
	f.exprs[e] = c
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		switch e := e.(type) {
		case *ast.CompositeLit:
			f.made = append(f.made, c)
		case *ast.CallExpr:
			if fun := info.Types[e.Fun]; fun.IsType() || fun.IsBuiltin() {
				f.made = append(f.made, c)
			}
		}
	}
	return c
}

func (f *flows) value(info *types.Info, e ast.Expr) *class {
	tv := info.Types[e]
	if tv.Value != nil {
		if tv.Value.Kind() != constant.String {
			return &class{}
		}
		return &class{names: []string{constant.StringVal(tv.Value)}}
	}
	if tv.IsNil() {
		return &class{}
	}
	switch e := e.(type) {
	case *ast.Ident:
		if v, ok := info.ObjectOf(e).(*types.Var); ok {
			return f.variable(v)
		}
	case *ast.SelectorExpr:
		if v, ok := info.Uses[e.Sel].(*types.Var); ok {
			return f.variable(v)
		}
	case *ast.IndexExpr:
		return f.of(info, e.X)
	case *ast.SliceExpr:
		return f.of(info, e.X)
	case *ast.StarExpr:
		return f.of(info, e.X)
	case *ast.TypeAssertExpr:
		return f.asserted(info, e.X, info.TypeOf(e))
	case *ast.UnaryExpr:
		if e.Op == token.AND || e.Op == token.ARROW {
			return f.of(info, e.X)
		}
	case *ast.BinaryExpr:
		// A name is in one of the two when what is between them cannot be part
		// of a name.
		if e.Op == token.ADD && (breaks(info, e.X, false) || breaks(info, e.Y, true)) {
			return &class{from: []*class{f.of(info, e.X), f.of(info, e.Y)}}
		}
	case *ast.CompositeLit:
		c := &class{}
		t := info.TypeOf(e)
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				f.into(info, c, element(t, true), kv.Key)
				elt = kv.Value
			}
			f.into(info, c, element(t, false), elt)
		}
		return c
	case *ast.CallExpr:
		return f.call(info, e, 0)
	}
	return nil
}

// element is the type of the keys or of the elements of a container.
func element(t types.Type, key bool) types.Type {
	switch t := t.Underlying().(type) {
	case *types.Map:
		if key {
			return t.Key()
		}
		return t.Elem()
	case interface{ Elem() types.Type }:
		if key {
			return types.Typ[types.Int]
		}
		return t.Elem()
	}
	return nil
}

// elementOver is the type that a range over t gives first, or second.
func elementOver(t types.Type, first bool) types.Type {
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		return elementOver(u.Elem(), first)
	case *types.Chan:
		return u.Elem()
	}
	return element(t, first)
}

// into has the value of e go to dst, of type dt.
func (f *flows) into(info *types.Info, dst *class, dt types.Type, e ast.Expr) {
	f.flow(dst, dt, f.of(info, e), info.TypeOf(e))
}

// asserted is the class of x as a value of type t.
func (f *flows) asserted(info *types.Info, x ast.Expr, t types.Type) *class {
	c := &class{}
	if n, ok := types.Unalias(t).(*types.Named); ok {
		// Another interface can have been given it, by its type.
		c.take(f.typeClass(n))
	} else if p, ok := types.Unalias(t).(*types.Pointer); (!ok || !isNamed(p.Elem())) && !holds(info.TypeOf(x)) {
		return lost()
	}
	f.flow(c, t, f.of(info, x), info.TypeOf(x))
	return c
}

func isNamed(t types.Type) bool {
	_, ok := types.Unalias(t).(*types.Named)
	return ok
}

// breaks reports whether the string e starts, or ends, with a character that
// no name has.
func breaks(info *types.Info, e ast.Expr, start bool) bool {
	e = ast.Unparen(e)
	if v := info.Types[e].Value; v != nil && v.Kind() == constant.String {
		s := constant.StringVal(v)
		r, size := utf8.DecodeLastRuneInString(s)
		if start {
			r, size = utf8.DecodeRuneInString(s)
		}
		return size > 0 && r != utf8.RuneError && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		if start {
			return breaks(info, b.X, true)
		}
		return breaks(info, b.Y, false)
	}
	return false
}

// call is the class of a result of a call.
func (f *flows) call(info *types.Info, call *ast.CallExpr, index int) *class {
	fun := info.Types[call.Fun]
	switch {
	case fun.IsType():
		arg := info.TypeOf(call.Args[0])
		if fixed(fun.Type) && !fixed(arg) {
			return lost() // of bytes or runes
		}
		c := &class{}
		f.into(info, c, fun.Type, call.Args[0])
		return c
	case fun.IsBuiltin():
		c := &class{}
		switch name(call.Fun).Name {
		case "make":
		case "new":
			if !info.Types[call.Args[0]].IsType() { // new("a")
				f.into(info, c, info.TypeOf(call.Args[0]), call.Args[0])
			}
		case "min", "max":
			for _, a := range call.Args {
				f.into(info, c, info.TypeOf(call), a)
			}
		case "append":
			f.into(info, c, info.TypeOf(call), call.Args[0])
			for _, a := range call.Args[1:] {
				t := info.TypeOf(call)
				if call.Ellipsis == token.NoPos {
					t = element(core(t), false)
				}
				f.into(info, c, t, a)
			}
		default:
			return lost()
		}
		return c
	}
	fn := callee(info, call)
	if fn == nil {
		if s := f.signature(info.TypeOf(call.Fun)); index < len(s.results) {
			return s.results[index]
		}
		return lost()
	}
	if f.p.declares(fn) {
		return f.variable(fn.Signature().Results().At(index))
	}
	// A method of an interface can be one of any package, such as Name of
	// types.Object.
	if fn.Pkg() != nil && (fn.Pkg().Path() == "strings" && substrings[fn.Name()] || mixers[fn.Pkg().Path()]) {
		return f.moved(info, call)
	}
	return lost()
}

// core is the type that a type parameter stands for as far as its operations
// tell, or t.
func core(t types.Type) types.Type {
	p, ok := types.Unalias(t).(*types.TypeParam)
	if !ok {
		return t
	}
	for e := range p.Constraint().Underlying().(*types.Interface).EmbeddedTypes() {
		if u, ok := e.(*types.Union); ok {
			if u.Len() != 1 {
				continue
			}
			e = u.Term(0).Type()
		}
		if !types.IsInterface(e) {
			return e
		}
	}
	return t
}

// moved is the class of what a function of substrings or mixers is given,
// calls and returns.
func (f *flows) moved(info *types.Info, call *ast.CallExpr) *class {
	if c := f.exprs[call.Fun]; c != nil {
		return c
	}
	c := &class{}
	f.exprs[call.Fun] = c
	for _, a := range call.Args {
		t := info.TypeOf(a)
		if sig, ok := t.Underlying().(*types.Signature); ok {
			f.join(c, sig, map[*signature]bool{})
		} else {
			f.into(info, c, t, a)
		}
	}
	if sig, ok := info.TypeOf(call.Fun).(*types.Signature); ok {
		for v := range sig.Results().Variables() {
			if s, ok := v.Type().Underlying().(*types.Signature); ok {
				f.join(c, s, map[*signature]bool{})
			}
		}
	}
	return c
}

// join unites c with all that functions of type sig are given and return.
func (f *flows) join(c *class, sig *types.Signature, seen map[*signature]bool) {
	s := f.signature(sig)
	if seen[s] {
		return
	}
	seen[s] = true
	for _, tuple := range []*types.Tuple{sig.Params(), sig.Results()} {
		for v := range tuple.Variables() {
			if inner, ok := v.Type().Underlying().(*types.Signature); ok {
				f.join(c, inner, seen)
			}
		}
	}
	for _, d := range slices.Concat(s.params, s.results) {
		unite(c, d)
	}
}

// signature is that of the functions of type t, which are values.
func (f *flows) signature(t types.Type) *signature {
	sig, ok := core(t).Underlying().(*types.Signature)
	if !ok {
		return &signature{} // a type parameter for more than one type of function
	}
	if sig.Recv() != nil {
		sig = types.NewSignatureType(nil, nil, nil, sig.Params(), sig.Results(), sig.Variadic())
	}
	if s, ok := f.sigs.At(sig).(*signature); ok {
		return s
	}
	s := &signature{}
	for v := range sig.Params().Variables() {
		s.params = append(s.params, f.typed(&class{}, v.Type()))
	}
	for v := range sig.Results().Variables() {
		s.results = append(s.results, f.typed(&class{}, v.Type()))
	}
	f.sigs.Set(sig, s)
	return s
}

// generics unites a type of function that names a type parameter with all that
// it can stand for.
func (f *flows) generics() {
	for _, k := range f.sigs.Keys() {
		sig := k.(*types.Signature)
		if !generic(sig, map[types.Type]bool{}) {
			continue
		}
		s := f.signature(sig)
		f.sigs.Iterate(func(k types.Type, v any) {
			other := v.(*signature)
			if len(other.params) == len(s.params) && len(other.results) == len(s.results) {
				for i, c := range s.params {
					unite(c, other.params[i])
				}
				for i, c := range s.results {
					unite(c, other.results[i])
				}
			}
		})
	}
}

// generic reports whether t names a type parameter.
func generic(t types.Type, seen map[types.Type]bool) bool {
	t = types.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t := t.(type) {
	case *types.TypeParam:
		return true
	case *types.Named:
		for a := range t.TypeArgs().Types() {
			if generic(a, seen) {
				return true
			}
		}
		return false
	case *types.Map:
		return generic(t.Key(), seen) || generic(t.Elem(), seen)
	case interface{ Elem() types.Type }:
		return generic(t.Elem(), seen)
	case *types.Struct:
		for v := range t.Fields() {
			if generic(v.Type(), seen) {
				return true
			}
		}
	case *types.Signature:
		for _, tuple := range []*types.Tuple{t.Params(), t.Results()} {
			for v := range tuple.Variables() {
				if generic(v.Type(), seen) {
					return true
				}
			}
		}
	}
	return false
}

// dynamic returns the methods of the rules that a call of fn can mean when fn
// is a method of an interface.
func (f *flows) dynamic(fn *types.Func) []*types.Func {
	r := fn.Signature().Recv()
	if r == nil || !types.IsInterface(r.Type()) {
		return nil
	}
	out := []*types.Func{}
	for _, ms := range f.p.methods {
		for _, m := range ms {
			m := m.(*types.Func)
			if m.Name() == fn.Name() && m.Signature().Params().Len() == fn.Signature().Params().Len() && m.Signature().Results().Len() == fn.Signature().Results().Len() {
				out = append(out, m)
			}
		}
	}
	return out
}

// escape gives what a value of type t leads to, and its class c, to source that
// is not scanned.
func (f *flows) escape(c *class, t types.Type, written bool) {
	if t == nil {
		return
	}
	if c != nil && written && !fixed(t) {
		c.lose()
	}
	f.open(t, written)
}

// open gives up on the functions that t leads to, and with written on the
// fields.
func (f *flows) open(t types.Type, written bool) {
	t = types.Unalias(t)
	if sig, ok := t.Underlying().(*types.Signature); ok {
		s := f.signature(sig)
		if f.escaped[s] {
			return
		}
		f.escaped[s] = true
		for _, tuple := range []*types.Tuple{sig.Params(), sig.Results()} {
			for v := range tuple.Variables() {
				f.open(v.Type(), written)
			}
		}
		for _, c := range slices.Concat(s.params, s.results) {
			c.lose()
		}
		return
	}
	if !written || f.opened[t] {
		return
	}
	f.opened[t] = true
	if n, ok := t.(*types.Named); ok && holds(n) {
		f.typeClass(n).lose()
	}
	if _, ok := t.(*types.TypeParam); ok {
		return
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for v := range u.Fields() {
			if f.p.packages[v.Pkg()] {
				if c := f.variable(v); c != nil {
					c.lose()
				}
				f.open(v.Type(), written)
			}
		}
	case *types.Map:
		f.open(u.Key(), written)
		f.open(u.Elem(), written)
	case interface{ Elem() types.Type }:
		f.open(u.Elem(), written)
	}
}

func (f *flows) region(r region) {
	info := r.unit.Info
	ast.PreorderStack(r.node, nil, func(n ast.Node, stack []ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && info.Types[e].IsValue() {
			f.of(info, e)
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			// golyze and the packages that are not scanned can call an exported
			// method through an interface.
			if fn, ok := info.Defs[n.Name].(*types.Func); ok && fn.Signature().Recv() != nil {
				f.method(fn)
			}
		case *ast.FuncLit:
			sig := info.TypeOf(n).(*types.Signature)
			f.functionValue(sig, sig.Params(), sig.Results())
		case *ast.AssignStmt:
			f.assign(info, n)
		case *ast.ValueSpec:
			lhs := make([]ast.Expr, len(n.Names))
			for i, id := range n.Names {
				lhs[i] = id
			}
			if len(n.Values) > 0 {
				f.assignAll(info, lhs, n.Values)
			}
		case *ast.RangeStmt:
			f.ranged(info, n)
		case *ast.SendStmt:
			f.into(info, f.of(info, n.Chan), element(core(info.TypeOf(n.Chan)), false), n.Value)
		case *ast.TypeSwitchStmt:
			if a, ok := n.Assign.(*ast.AssignStmt); ok {
				x := ast.Unparen(a.Rhs[0]).(*ast.TypeAssertExpr).X
				for _, c := range n.Body.List {
					if v, ok := info.Implicits[c].(*types.Var); ok {
						f.flow(f.variable(v), v.Type(), f.asserted(info, x, v.Type()), v.Type())
					}
				}
			}
		case *ast.CompositeLit:
			f.literal(info, n)
		case *ast.CallExpr:
			f.arguments(info, n)
		case *ast.Ident:
			f.function(info, n, stack)
		case *ast.ReturnStmt:
			f.returns(info, r.node, n, stack)
		}
		return true
	})
}

func parent(stack []ast.Node) ast.Node {
	for _, s := range slices.Backward(stack) {
		if _, ok := s.(*ast.ParenExpr); !ok {
			return s
		}
	}
	return nil
}

func (f *flows) method(fn *types.Func) {
	recv := fn.Signature().Recv()
	t := recv.Type()
	if n, ok := types.Unalias(t).(*types.Named); ok && fixed(n) {
		f.variable(recv).take(f.typeClass(n))
	}
	if fn.Exported() {
		for v := range fn.Signature().Params().Variables() {
			if c := f.variable(v); c != nil {
				c.lose()
			}
		}
	}
}

func (f *flows) assign(info *types.Info, n *ast.AssignStmt) {
	if n.Tok == token.ASSIGN || n.Tok == token.DEFINE {
		// A type switch gives its variable a type for each case.
		if len(n.Rhs) == 1 {
			if x, ok := ast.Unparen(n.Rhs[0]).(*ast.TypeAssertExpr); ok && x.Type == nil {
				return
			}
		}
		f.assignAll(info, n.Lhs, n.Rhs)
		return
	}
	if dst := f.of(info, n.Lhs[0]); dst != nil && n.Tok == token.ADD_ASSIGN && breaks(info, n.Rhs[0], true) {
		f.into(info, dst, info.TypeOf(n.Lhs[0]), n.Rhs[0])
	} else if dst != nil {
		dst.lose()
	}
}

func (f *flows) assignAll(info *types.Info, lhs, rhs []ast.Expr) {
	for i, l := range lhs {
		if len(lhs) == len(rhs) {
			f.set(info, l, f.of(info, rhs[i]), info.TypeOf(rhs[i]))
		} else {
			c, t := f.part(info, rhs[0], i)
			f.set(info, l, c, t)
		}
	}
}

// part is the class and the type of a value of e, which gives several.
func (f *flows) part(info *types.Info, e ast.Expr, i int) (*class, types.Type) {
	e = ast.Unparen(e)
	call, ok := e.(*ast.CallExpr)
	if !ok { // v, ok := with a map, a channel or a type
		if i > 0 {
			return nil, types.Typ[types.Bool]
		}
		t := info.TypeOf(e)
		if tuple, ok := t.(*types.Tuple); ok {
			t = tuple.At(0).Type()
		}
		if !holds(t) {
			return nil, t
		}
		if x, ok := e.(*ast.TypeAssertExpr); ok {
			return f.typed(f.asserted(info, x.X, t), t), t
		}
		c := f.value(info, e)
		if c == nil {
			c = lost()
		}
		return f.typed(c, t), t
	}
	t := info.TypeOf(call).(*types.Tuple).At(i).Type()
	if !holds(t) {
		return nil, t
	}
	c := f.call(info, call, i)
	if c == nil {
		c = lost()
	}
	return f.typed(c, t), t
}

// set has c, of type t, go to lhs, or to a part of what it holds.
func (f *flows) set(info *types.Info, lhs ast.Expr, c *class, t types.Type) {
	lhs = ast.Unparen(lhs)
	if id, ok := lhs.(*ast.Ident); ok && id.Name == "_" {
		return
	}
	f.flow(f.of(info, lhs), info.TypeOf(lhs), c, t)
	if x, ok := lhs.(*ast.IndexExpr); ok {
		// The key goes into the map too, also when the value holds none.
		if xt := core(info.TypeOf(x.X)); xt != nil {
			f.into(info, f.of(info, x.X), element(xt, true), x.Index)
		}
	}
	if sel, ok := lhs.(*ast.SelectorExpr); ok {
		if v, ok := info.Uses[sel.Sel].(*types.Var); ok && !f.p.packages[v.Pkg()] {
			f.open(t, false)
		}
	}
}

func (f *flows) ranged(info *types.Info, n *ast.RangeStmt) {
	t := info.TypeOf(n.X)
	sig, _ := core(t).Underlying().(*types.Signature)
	for i, lhs := range []ast.Expr{n.Key, n.Value} {
		if lhs == nil {
			continue
		}
		if sig == nil {
			if id, ok := lhs.(*ast.Ident); ok && id.Name == "_" {
				continue
			}
			if lt := info.TypeOf(lhs); holds(lt) {
				f.set(info, lhs, f.of(info, n.X), lt)
			} else {
				f.convert(lt, elementOver(core(t), i == 0))
			}
			continue
		}
		yield := sig.Params().At(0).Type()
		f.set(info, lhs, f.signature(yield).params[i], yield.Underlying().(*types.Signature).Params().At(i).Type())
	}
}

// literal has the values of a struct literal go to its fields.
func (f *flows) literal(info *types.Info, lit *ast.CompositeLit) {
	t := info.TypeOf(lit)
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	st, ok := core(t).Underlying().(*types.Struct)
	if !ok {
		return
	}
	for i, e := range lit.Elts {
		var v *types.Var
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			v, _ = info.Uses[kv.Key.(*ast.Ident)].(*types.Var)
			e = kv.Value
		} else {
			v = st.Field(i)
		}
		if v == nil {
			continue
		}
		f.into(info, f.variable(v), v.Type(), e)
		if !f.p.packages[v.Pkg()] {
			f.open(info.TypeOf(e), false)
		}
	}
}

// arguments has the arguments of a call go to the parameters.
func (f *flows) arguments(info *types.Info, call *ast.CallExpr) {
	fun := info.Types[call.Fun]
	if fun.IsType() {
		f.convert(fun.Type, info.TypeOf(call.Args[0]))
		return
	}
	if fun.IsBuiltin() {
		if name(call.Fun).Name == "copy" {
			f.into(info, f.of(info, call.Args[0]), info.TypeOf(call.Args[0]), call.Args[1])
		}
		return
	}
	fn := callee(info, call)
	if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && info.Selections[sel] != nil && info.Selections[sel].Kind() == types.MethodExpr {
		fn = nil // The receiver is an argument: function connects the method.
	}
	if fn == nil {
		sig, ok := core(info.TypeOf(call.Fun)).Underlying().(*types.Signature)
		if !ok {
			for _, a := range call.Args {
				f.escape(f.of(info, a), info.TypeOf(a), true)
			}
			return
		}
		s := f.signature(sig)
		f.give(info, call, sig, func(i int) *class { return s.params[i] })
		f.unseen(info, call, sig)
		if v := field(info, call.Fun); v != nil && !f.p.packages[v.Pkg()] {
			// Such as pass.ImportObjectFact.
			for _, a := range call.Args {
				f.escape(f.of(info, a), info.TypeOf(a), !strings.HasPrefix(v.Name(), "Export") && !strings.HasPrefix(v.Name(), "Report"))
			}
		}
		return
	}
	if f.p.declares(fn) {
		sig := fn.Signature()
		f.give(info, call, sig, func(i int) *class { return f.variable(sig.Params().At(i)) })
		return
	}
	for _, m := range f.dynamic(fn) {
		sig := m.Signature()
		f.give(info, call, sig, func(i int) *class { return f.variable(sig.Params().At(i)) })
	}
	if f.p.packages[fn.Pkg()] {
		f.unseen(info, call, fn.Signature())
		return
	}
	if fn.Pkg() != nil && mixers[fn.Pkg().Path()] {
		f.moved(info, call)
		return
	}
	for _, a := range call.Args {
		f.escape(f.of(info, a), info.TypeOf(a), !reads(fn))
	}
	// A function that it returns can give anything.
	if fn.Pkg() == nil || fn.Pkg().Path() != "strings" || !substrings[fn.Name()] {
		for v := range fn.Signature().Results().Variables() {
			f.open(v.Type(), false)
		}
		if t := info.TypeOf(call); t != nil {
			if _, ok := t.(*types.Tuple); !ok {
				f.open(t, false)
			}
		}
	}
}

// unseen gives up on what a call through an interface or a function value can
// have a function that is not scanned write, such as Decode of json.Decoder. It
// knows no type of the rules, so it gets one of theirs as an interface.
func (f *flows) unseen(info *types.Info, call *ast.CallExpr, sig *types.Signature) {
	n := sig.Params().Len()
	for i, a := range call.Args {
		if n == 0 {
			return
		}
		t := sig.Params().At(min(i, n-1)).Type()
		if sig.Variadic() && i >= n-1 && call.Ellipsis == token.NoPos {
			t = element(t, false)
		}
		if at := info.TypeOf(a); types.IsInterface(t) && !isTuple(at) {
			f.escape(f.of(info, a), at, true)
		}
	}
}

// field is the variable or the field that the function of a call is in.
func field(info *types.Info, e ast.Expr) *types.Var {
	if id := name(e); id != nil {
		v, _ := info.Uses[id].(*types.Var)
		return v
	}
	return nil
}

func (f *flows) give(info *types.Info, call *ast.CallExpr, sig *types.Signature, param func(int) *class) {
	n := sig.Params().Len()
	for i := range n {
		t := sig.Params().At(i).Type()
		switch {
		case len(call.Args) == 1 && isTuple(info.TypeOf(call.Args[0])): // f(g())
			tuple := info.TypeOf(call.Args[0]).(*types.Tuple)
			last := i
			if sig.Variadic() && i == n-1 {
				last = tuple.Len() - 1
				t = element(t, false)
			}
			for j := i; j <= last; j++ {
				c, ct := f.part(info, call.Args[0], j)
				f.flow(param(i), t, c, ct)
			}
		case sig.Variadic() && i == n-1 && call.Ellipsis == token.NoPos:
			for _, a := range call.Args[min(i, len(call.Args)):] {
				f.into(info, param(i), element(t, false), a)
			}
		case i < len(call.Args):
			f.into(info, param(i), t, call.Args[i])
		}
	}
}

func isTuple(t types.Type) bool {
	_, ok := t.(*types.Tuple)
	return ok
}

// function connects a function or method that is used as a value with the
// signature of its type.
func (f *flows) function(info *types.Info, id *ast.Ident, stack []ast.Node) {
	fn, ok := info.Uses[id].(*types.Func)
	if !ok {
		return
	}
	var e ast.Expr = id
	expression := false
	for _, n := range slices.Backward(stack) {
		switch x := n.(type) {
		case *ast.CallExpr:
			if ast.Unparen(x.Fun) == e && !expression {
				return
			}
		case *ast.SelectorExpr:
			if x.Sel == id {
				e = x
				expression = info.Selections[x] != nil && info.Selections[x].Kind() == types.MethodExpr
				continue
			}
		case *ast.ParenExpr:
			e = x
			continue
		case *ast.IndexExpr:
			if x.X == e {
				e = x
				continue
			}
		case *ast.IndexListExpr:
			e = x
			continue
		}
		break
	}
	sig, ok := info.TypeOf(e).(*types.Signature)
	if !ok {
		return
	}
	fn = fn.Origin()
	if f.p.declares(fn) {
		f.declaredValue(sig, fn, expression)
		return
	}
	for _, m := range f.dynamic(fn) {
		f.declaredValue(sig, m, expression)
	}
	if !f.p.packages[fn.Pkg()] {
		f.open(sig, true)
	}
}

func (f *flows) declaredValue(sig *types.Signature, fn *types.Func, expression bool) {
	params := fn.Signature().Params()
	if expression {
		// The receiver is the first parameter, and has the class of its type.
		vars := []*types.Var{fn.Signature().Recv()}
		for v := range params.Variables() {
			vars = append(vars, v)
		}
		params = types.NewTuple(vars...)
	}
	f.functionValue(sig, params, fn.Signature().Results())
}

// functionValue has what a function of type sig is given go to params, and
// what it returns come from results.
func (f *flows) functionValue(sig *types.Signature, params, results *types.Tuple) {
	s := f.signature(sig)
	for i := range params.Len() {
		v := params.At(i)
		f.flow(f.variable(v), v.Type(), s.params[i], sig.Params().At(i).Type())
	}
	for i := range results.Len() {
		v := results.At(i)
		f.flow(s.results[i], sig.Results().At(i).Type(), f.variable(v), v.Type())
	}
}

func (f *flows) returns(info *types.Info, decl ast.Node, n *ast.ReturnStmt, stack []ast.Node) {
	var results *types.Tuple
	if fd, ok := decl.(*ast.FuncDecl); ok {
		results = info.Defs[fd.Name].(*types.Func).Signature().Results()
	}
	for _, s := range slices.Backward(stack) {
		if lit, ok := s.(*ast.FuncLit); ok {
			results = info.TypeOf(lit).(*types.Signature).Results()
			break
		}
	}
	if results == nil || len(n.Results) == 0 {
		return
	}
	for i := range results.Len() {
		v := results.At(i)
		if len(n.Results) == results.Len() {
			f.into(info, f.variable(v), v.Type(), n.Results[i])
		} else {
			c, t := f.part(info, n.Results[0], i)
			f.flow(f.variable(v), v.Type(), c, t)
		}
	}
}
