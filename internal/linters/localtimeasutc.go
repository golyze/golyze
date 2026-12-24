package linters

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const localTimeDoc = `Report local time written as UTC.
A layout that ends in a literal Z, UTC or GMT, such as http.TimeFormat, says
that the time is UTC, but Format does not convert it: outside UTC the text is
wrong by the offset of the zone. Call UTC on the time first, unless other code
already makes up for the offset.

The rule reports a time only when all its sources are known to be local:
time.Now, time.Unix, the ModTime of an fs.FileInfo, and variables, fields and
results of the package that hold only such values. It does not report a
parameter, a value from another package, a value whose address is taken, nor an
exported field of a struct that decoding can set: one whose pointer is used as
any, also as a type parameter, or that is a type argument of a generic type, or
of a function that can make its values. It reports nothing in a package that assigns time.Local, and does not read
test files.`

func localTimeAsUTCCheck() *Check {
	a := &analysis.Analyzer{Name: "localtimeasutc", Doc: localTimeDoc, Requires: []*analysis.Analyzer{inspect.Analyzer}, Run: runLocalTime}
	return &Check{Name: "local-time-as-utc", Analyzer: a, Doc: firstLine(localTimeDoc), IgnoresGoMod: true}
}

// timeNode is a variable or a field, with result -1, or a result of a function.
type timeNode struct {
	obj    types.Object
	result int
}

// timeValues is what a node gets its values from.
type timeValues struct {
	local, unknown bool
	from           []timeNode
}

type localTimes struct {
	pass  *analysis.Pass
	nodes map[timeNode]*timeValues
	// decoded are the types that decodable has been through.
	decoded map[decodedType]bool
	// zoneSet: the package assigns time.Local, which may then be UTC.
	zoneSet bool
}

type decodedType struct {
	t      types.Type
	shared bool
}

// utcCall is a call that formats a time with a layout that says UTC.
type utcCall struct {
	call *ast.CallExpr
	recv timeValues
	says string
}

func runLocalTime(pass *analysis.Pass) (any, error) {
	root := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector).Root()
	var files []inspector.Cursor
	for file := range root.Children() {
		if !strings.HasSuffix(pass.Fset.PositionFor(file.Node().Pos(), false).Filename, "_test.go") {
			files = append(files, file)
		}
	}
	l := &localTimes{pass: pass, nodes: map[timeNode]*timeValues{}, decoded: map[decodedType]bool{}}
	var calls []utcCall
	for _, file := range files {
		for cur := range file.Preorder((*ast.CallExpr)(nil)) {
			if c, ok := l.formats(cur.Node().(*ast.CallExpr)); ok {
				calls = append(calls, c)
			}
		}
	}
	// Most packages have no such call, and need no look at where values come from.
	if len(calls) == 0 {
		return nil, nil
	}
	for _, file := range files {
		l.collect(file)
	}
	l.instances(files)
	for _, c := range calls {
		if !l.zoneSet && l.local(c.recv) {
			pass.ReportRangef(c.call, "the layout says %s, but this is local time: call .UTC() first, after looking for code that already makes up for the offset", c.says)
		}
	}
	return nil, nil
}

func (l *localTimes) formats(call *ast.CallExpr) (utcCall, bool) {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return utcCall{}, false
	}
	s := l.pass.TypesInfo.Selections[sel]
	if s == nil || s.Kind() != types.MethodVal || !isTimeMethod(s.Obj(), "Format", "AppendFormat") {
		return utcCall{}, false
	}
	// The layout is the last argument of both.
	layout := l.pass.TypesInfo.Types[call.Args[len(call.Args)-1]].Value
	if layout == nil || layout.Kind() != constant.String {
		return utcCall{}, false
	}
	for _, says := range []string{"Z", "UTC", "GMT"} {
		if strings.HasSuffix(constant.StringVal(layout), says) {
			c := utcCall{call: call, says: says}
			l.receiver(sel, s, &c.recv)
			return c, true
		}
	}
	return utcCall{}, false
}

func isTimeMethod(obj types.Object, names ...string) bool {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "time" {
		return false
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return false
	}
	t := recv.Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	return isTime(t) && (len(names) == 0 || slices.Contains(names, fn.Name()))
}

func isTime(t types.Type) bool {
	return t != nil && isNamed(t, "time", "Time")
}

// receiver adds to v where the receiver of a method comes from: the operand, or
// the embedded field that the method is promoted through.
func (l *localTimes) receiver(sel *ast.SelectorExpr, s *types.Selection, v *timeValues) {
	if field := embedded(s); field != nil {
		l.variable(field, v)
		return
	}
	l.value(sel.X, v)
}

// embedded returns the last embedded field on the way to a method, or nil.
func embedded(s *types.Selection) *types.Var {
	t := s.Recv()
	var field *types.Var
	for _, i := range s.Index()[:len(s.Index())-1] {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		st, ok := t.Underlying().(*types.Struct)
		if !ok {
			return nil
		}
		field = st.Field(i)
		t = field.Type()
	}
	return field
}

// variable adds a variable or field to what v comes from.
func (l *localTimes) variable(obj *types.Var, v *timeValues) {
	// The type of a generic field, as declared, is not a time: what the generic
	// code stores in it is not followed.
	if obj.Pkg() != l.pass.Pkg || !isTime(obj.Origin().Type()) {
		v.unknown = true
		return
	}
	v.from = append(v.from, timeNode{obj.Origin(), -1})
}

// value adds to v where the value of an expression comes from.
func (l *localTimes) value(e ast.Expr, v *timeValues) {
	info := l.pass.TypesInfo
	switch e := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		// The zero time says nothing either way.
		return
	case *ast.Ident:
		if obj, ok := info.Uses[e].(*types.Var); ok {
			l.variable(obj, v)
			return
		}
	case *ast.SelectorExpr:
		// A field, or a variable of another package.
		if obj, ok := info.Uses[e.Sel].(*types.Var); ok {
			l.variable(obj, v)
			return
		}
	case *ast.CallExpr:
		l.result(e, 0, v)
		return
	}
	v.unknown = true
}

// result adds to v where the i-th result of a call comes from.
func (l *localTimes) result(call *ast.CallExpr, i int, v *timeValues) {
	fn, ok := typeutil.Callee(l.pass.TypesInfo, call).(*types.Func)
	if !ok || fn.Pkg() == nil {
		v.unknown = true
		return
	}
	sel, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	var method *types.Selection
	if sel != nil {
		if s := l.pass.TypesInfo.Selections[sel]; s != nil && s.Kind() == types.MethodVal {
			method = s
		}
	}
	switch {
	case fn.Pkg() == l.pass.Pkg:
		v.from = append(v.from, timeNode{fn.Origin(), i})
	case fn.Pkg().Path() == "time" && fn.Signature().Recv() == nil && (fn.Name() == "Now" || fn.Name() == "Unix"):
		v.local = true
	// fs.FileInfo is the only type of io/fs with a ModTime.
	case fn.Pkg().Path() == "io/fs" && fn.Name() == "ModTime":
		v.local = true
	case method != nil && isTimeMethod(fn, "Add", "AddDate", "Truncate", "Round"):
		l.receiver(sel, method, v)
	default:
		v.unknown = true
	}
}

// node returns the values of a variable, field or result, to add to.
func (l *localTimes) node(n timeNode) *timeValues {
	v := l.nodes[n]
	if v == nil {
		v = &timeValues{}
		l.nodes[n] = v
	}
	return v
}

// target returns the values of what an expression assigns to, or nil if it is
// not a variable or field of the package that holds a time.
func (l *localTimes) target(e ast.Expr) *timeValues {
	var id *ast.Ident
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		id = e
	case *ast.SelectorExpr:
		id = e.Sel
	default:
		return nil
	}
	return l.declared(l.pass.TypesInfo.ObjectOf(id))
}

func (l *localTimes) declared(obj types.Object) *timeValues {
	v, ok := obj.(*types.Var)
	if !ok || v.Pkg() != l.pass.Pkg || !isTime(v.Origin().Type()) {
		return nil
	}
	return l.node(timeNode{v.Origin(), -1})
}

func (l *localTimes) unknown(v *timeValues) {
	if v != nil {
		v.unknown = true
	}
}

// assign records what each of lhs gets from rhs.
func (l *localTimes) assign(lhs, rhs []ast.Expr) {
	for i, e := range lhs {
		v := l.target(e)
		if v == nil {
			continue
		}
		if len(lhs) == len(rhs) {
			l.value(rhs[i], v)
		} else if call, ok := ast.Unparen(rhs[0]).(*ast.CallExpr); ok {
			l.result(call, i, v)
		} else {
			v.unknown = true
		}
	}
}

// collect records where the variables, fields and results of a file get their
// values from.
func (l *localTimes) collect(file inspector.Cursor) {
	info := l.pass.TypesInfo
	for cur := range file.Preorder() {
		switch n := cur.Node().(type) {
		case *ast.AssignStmt:
			if n.Tok == token.ASSIGN || n.Tok == token.DEFINE {
				l.assign(n.Lhs, n.Rhs)
				l.setsZone(n.Lhs)
				if len(n.Lhs) == len(n.Rhs) {
					for i, e := range n.Lhs {
						l.moved(info.TypeOf(e), n.Rhs[i])
					}
				}
			}
		case *ast.SendStmt:
			if ch, ok := info.TypeOf(n.Chan).Underlying().(*types.Chan); ok {
				l.moved(ch.Elem(), n.Value)
			}
		case *ast.ValueSpec:
			if len(n.Values) > 0 {
				lhs := make([]ast.Expr, len(n.Names))
				for i, name := range n.Names {
					lhs[i] = name
				}
				l.assign(lhs, n.Values)
				if len(lhs) == len(n.Values) && n.Type != nil {
					for _, value := range n.Values {
						l.moved(info.TypeOf(n.Type), value)
					}
				}
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if e != nil {
					l.unknown(l.target(e))
				}
			}
		case *ast.CompositeLit:
			l.literal(n)
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				l.unknown(l.target(n.X))
			}
		case *ast.SelectorExpr:
			// The pointer methods of Time decode into it.
			if s := info.Selections[n]; s != nil && isTimeMethod(s.Obj(), "UnmarshalBinary", "UnmarshalJSON", "UnmarshalText", "GobDecode") {
				if field := embedded(s); field != nil {
					l.unknown(l.declared(field))
				} else {
					l.unknown(l.target(n.X))
				}
			}
		case *ast.CallExpr:
			l.passed(n)
		case *ast.FuncDecl:
			l.signature(n)
		case *ast.FuncType:
			// Callers give a parameter its value.
			for _, field := range n.Params.List {
				for _, name := range field.Names {
					l.unknown(l.declared(info.Defs[name]))
				}
			}
		case *ast.ReturnStmt:
			l.returns(cur, n)
		case *ast.CaseClause:
			// The variable of a type switch gets the value that is switched on.
			l.unknown(l.declared(info.Implicits[n]))
		}
	}
}

func (l *localTimes) literal(n *ast.CompositeLit) {
	t := l.pass.TypesInfo.TypeOf(n)
	// The elements of a slice of pointers can leave out &T.
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	var elem types.Type
	switch u := t.Underlying().(type) {
	case *types.Struct:
		l.fields(n, u)
		return
	case *types.Slice:
		elem = u.Elem()
	case *types.Array:
		elem = u.Elem()
	case *types.Map:
		elem = u.Elem()
	}
	for _, e := range n.Elts {
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			e = kv.Value
		}
		l.moved(elem, e)
	}
}

func (l *localTimes) fields(n *ast.CompositeLit, st *types.Struct) {
	for i, e := range n.Elts {
		var field *types.Var
		if kv, ok := e.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok {
				field, _ = l.pass.TypesInfo.Uses[id].(*types.Var)
				e = kv.Value
			}
		} else if i < st.NumFields() {
			field = st.Field(i)
		}
		if field == nil {
			continue
		}
		l.moved(field.Type(), e)
		if v := l.declared(field); v != nil {
			l.value(e, v)
		}
	}
}

// moved makes unknown what writes can then not be followed to when the value
// of e gets the type to: the fields that decoding sets through any, and those
// of two struct types with the same layout.
func (l *localTimes) moved(to types.Type, e ast.Expr) {
	from := l.pass.TypesInfo.TypeOf(e)
	if to == nil || from == nil {
		return
	}
	if takesReflected(to) {
		l.decodable(from, false, 0)
		return
	}
	a, b := structOf(from), structOf(to)
	if a == nil || b == nil || a.NumFields() == 0 || b.NumFields() == 0 || a.Field(0).Origin() == b.Field(0).Origin() {
		return
	}
	for _, st := range []*types.Struct{a, b} {
		for f := range st.Fields() {
			l.unknown(l.declared(f))
		}
	}
}

// instances makes unknown the fields of the type arguments whose values generic
// code can make itself, as decode[T]([]byte) (T, error) does: all those of a
// generic type, for its methods, and those of a function that has no parameter
// of the type or gets a pointer to decode them through.
func (l *localTimes) instances(files []inspector.Cursor) {
	info := l.pass.TypesInfo
	for _, file := range files {
		for cur := range file.Preorder((*ast.Ident)(nil)) {
			id := cur.Node().(*ast.Ident)
			instance, ok := info.Instances[id]
			if !ok {
				continue
			}
			var sig *types.Signature
			if fn, ok := info.Uses[id].(*types.Func); ok {
				sig = fn.Origin().Signature()
			}
			for i := range instance.TypeArgs.Len() {
				if sig == nil || makes(sig, sig.TypeParams().At(i)) {
					l.decodable(instance.TypeArgs.At(i), true, 0)
				}
			}
		}
	}
}

func makes(sig *types.Signature, param *types.TypeParam) bool {
	for v := range sig.Params().Variables() {
		if p, ok := v.Type().(*types.Pointer); ok && mentions(p.Elem(), param) {
			return true
		}
	}
	return !mentions(sig.Params(), param)
}

// mentions reports whether a type is made of a type parameter.
func mentions(t types.Type, param *types.TypeParam) bool {
	switch t := t.(type) {
	case *types.TypeParam:
		return t == param
	case *types.Tuple:
		for v := range t.Variables() {
			if mentions(v.Type(), param) {
				return true
			}
		}
	case *types.Pointer:
		return mentions(t.Elem(), param)
	case *types.Slice:
		return mentions(t.Elem(), param)
	case *types.Array:
		return mentions(t.Elem(), param)
	case *types.Chan:
		return mentions(t.Elem(), param)
	case *types.Map:
		return mentions(t.Key(), param) || mentions(t.Elem(), param)
	case *types.Signature:
		return mentions(t.Params(), param) || mentions(t.Results(), param)
	case *types.Named:
		for arg := range t.TypeArgs().Types() {
			if mentions(arg, param) {
				return true
			}
		}
	}
	return false
}

// setsZone notes an assignment to time.Local.
func (l *localTimes) setsZone(lhs []ast.Expr) {
	for _, e := range lhs {
		if sel, ok := ast.Unparen(e).(*ast.SelectorExpr); ok {
			if v, ok := l.pass.TypesInfo.Uses[sel.Sel].(*types.Var); ok && v.Pkg() != nil && v.Pkg().Path() == "time" && v.Name() == "Local" {
				l.zoneSet = true
			}
		}
	}
}

// signature records the receiver as unknown, and ties named results to the
// variables, which a deferred call can change.
func (l *localTimes) signature(n *ast.FuncDecl) {
	fn, ok := l.pass.TypesInfo.Defs[n.Name].(*types.Func)
	if !ok {
		return
	}
	sig := fn.Signature()
	if recv := sig.Recv(); recv != nil {
		l.unknown(l.declared(recv))
	}
	for i := range sig.Results().Len() {
		if r := sig.Results().At(i); r.Name() != "" && r.Name() != "_" && isTime(r.Type()) {
			v := l.node(timeNode{fn, i})
			v.from = append(v.from, timeNode{r, -1})
		}
	}
}

// returns records what a return statement gives the results of its function:
// the variables of named ones, and otherwise those of a declared function.
func (l *localTimes) returns(at inspector.Cursor, n *ast.ReturnStmt) {
	info := l.pass.TypesInfo
	var fn types.Object
	var sig *types.Signature
	for f := range at.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
		switch f := f.Node().(type) {
		case *ast.FuncDecl:
			if obj, ok := info.Defs[f.Name].(*types.Func); ok {
				fn, sig = obj, obj.Signature()
			}
		case *ast.FuncLit:
			sig, _ = info.TypeOf(f).(*types.Signature)
		}
		break
	}
	if sig == nil || len(n.Results) == 0 {
		return
	}
	results := sig.Results()
	for i := range results.Len() {
		r := results.At(i)
		if len(n.Results) == results.Len() {
			l.moved(r.Type(), n.Results[i])
		}
		if !isTime(r.Type()) {
			continue
		}
		var v *timeValues
		switch {
		case r.Name() != "" && r.Name() != "_":
			v = l.declared(r)
		case fn != nil:
			v = l.node(timeNode{fn, i})
		}
		if v == nil {
			continue
		}
		if len(n.Results) == results.Len() {
			l.value(n.Results[i], v)
		} else if call, ok := ast.Unparen(n.Results[0]).(*ast.CallExpr); ok {
			l.result(call, i, v)
		}
	}
}

// passed makes unknown what a call can set by reflection or conversion.
func (l *localTimes) passed(call *ast.CallExpr) {
	info := l.pass.TypesInfo
	if tv := info.Types[call.Fun]; tv.IsType() {
		l.moved(tv.Type, call.Args[0])
		return
	}
	var sig *types.Signature
	if fn, ok := typeutil.Callee(info, call).(*types.Func); ok {
		// The signature of a generic function, not of its instance.
		sig = fn.Origin().Signature()
	} else if t := info.TypeOf(call.Fun); t != nil {
		sig, _ = t.Underlying().(*types.Signature)
	}
	if sig == nil {
		return
	}
	params := sig.Params()
	for i, arg := range call.Args {
		var param types.Type
		switch {
		case sig.Variadic() && i >= params.Len()-1:
			if s, ok := params.At(params.Len() - 1).Type().(*types.Slice); ok {
				param = s.Elem()
			}
		case i < params.Len():
			param = params.At(i).Type()
		}
		if param != nil {
			l.moved(param, arg)
		}
	}
}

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

// takesReflected reports whether a type is any, a type parameter constrained
// by it, or a pointer to one of them: what reflection decodes into.
func takesReflected(t types.Type) bool {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	i, ok := t.Underlying().(*types.Interface)
	return ok && i.NumMethods() == 0 && i.IsMethodSet()
}

// decodable makes unknown the exported fields that can be set through a value
// of type t. shared says that a pointer, slice or map leads to here.
func (l *localTimes) decodable(t types.Type, shared bool, depth int) {
	// A type can hold itself. The depth bounds instances of a generic type that
	// are identical but not one object.
	key := decodedType{t, shared}
	if t == nil || depth > 100 || l.decoded[key] {
		return
	}
	l.decoded[key] = true
	switch u := t.Underlying().(type) {
	case *types.Pointer:
		l.decodable(u.Elem(), true, depth+1)
	case *types.Slice:
		l.decodable(u.Elem(), true, depth+1)
	case *types.Map:
		l.decodable(u.Elem(), true, depth+1)
	case *types.Array:
		l.decodable(u.Elem(), shared, depth+1)
	case *types.Struct:
		if !shared {
			return
		}
		for f := range u.Fields() {
			if f.Exported() || f.Embedded() {
				l.unknown(l.declared(f))
				l.decodable(f.Type(), true, depth+1)
			}
		}
	}
}

// local reports whether a value has a source that is known to be local, and
// none that is unknown.
func (l *localTimes) local(v timeValues) bool {
	local := false
	seen := map[timeNode]bool{}
	todo := []*timeValues{&v}
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if v.unknown {
			return false
		}
		local = local || v.local
		for _, n := range v.from {
			if seen[n] {
				continue
			}
			seen[n] = true
			switch next := l.nodes[n]; {
			case next != nil:
				todo = append(todo, next)
			// A variable or field without values holds only the zero time. A
			// function without is one whose body does not say: a method of an
			// interface, a generic result, or one written elsewhere.
			case n.result >= 0:
				return false
			}
		}
	}
	return local
}
