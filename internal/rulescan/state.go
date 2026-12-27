package rulescan

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/ssa"

	"github.com/golyze/golyze/internal/check"
)

// Stateful is a rule that cannot run on two packages at once: it writes, while it
// checks a package, to a variable of a package or to something else that all its
// runs share, or it uses such a variable that another rule writes to.
type Stateful struct {
	// Module is the import path of the rule's module, and Rule the place of the
	// rule in its Analyzers. It is negative when the source does not list the
	// rules one by one, and then stands for all of them.
	Module string
	Rule   int
	// Group is the same for rules that share what they write to.
	Group int
	// Writes says where, one line for each place.
	Writes []string
}

// stateful finds the rules of roots that keep state between packages.
//
// It follows the values that lead to memory which outlives the run of a rule on
// one package: variables of packages, and what the code that makes an analyzer
// gives to its Run function, as variables of a closure or as a receiver. A write
// through such a value is state. Not followed are writes through reflection, unsafe
// and C, and those of standard library functions that are not in mutates.
//
// A write that sync.Once lets one run do counts for none, and so does one to a place
// that all rules use only while they hold the same mutex.
func (s *scan) stateful(src *source, roots []*check.Unit) {
	// The rest of the scan is still good.
	defer func() {
		if r := recover(); r != nil {
			var modules []string
			for _, u := range roots {
				modules = append(modules, u.Pkg.PkgPath)
			}
			s.state = AllStateful(modules, fmt.Sprintf("looking for state in the source failed: %v", r))
		}
	}()
	w := newWrites(s.fset, src)
	type rule struct {
		Stateful
		found map[place]*accesses
	}
	var rules []*rule
	// all has the accesses of all rules to what a variable of a package leads to.
	all := map[place]*accesses{}
	for _, u := range roots {
		starts, listed := eachRule(u)
		for i, regions := range starts {
			if !listed {
				i = -1
			}
			p := newProgram(src, regions)
			s.opens(p, u.Pkg.PkgPath, i)
			r := &rule{Stateful: Stateful{Module: u.Pkg.PkgPath, Rule: i, Group: len(rules)}, found: w.of(p)}
			rules = append(rules, r)
			for at, a := range r.found {
				if at.of == nil {
					continue
				}
				if all[at] == nil {
					all[at] = &accesses{writes: map[string]bool{}}
				}
				all[at].locks = all[at].locks.both(a.locks)
				maps.Copy(all[at].writes, a.writes)
			}
		}
	}
	// by has the rules for each write.
	by := map[string][]*rule{}
	for _, r := range rules {
		writes := map[string]bool{}
		for at, a := range r.found {
			if at.of != nil {
				a = all[at]
			}
			if !a.guarded() {
				maps.Copy(writes, a.writes)
			}
		}
		r.Writes = slices.Sorted(maps.Keys(writes))
		for _, at := range r.Writes {
			by[at] = append(by[at], r)
		}
	}
	for _, same := range by {
		for _, r := range same[1:] {
			from, to := r.Group, same[0].Group
			for _, o := range rules {
				if o.Group == from {
					o.Group = to
				}
			}
		}
	}
	for _, r := range rules {
		if len(r.Writes) > 0 {
			s.state = append(s.state, r.Stateful)
		}
	}
}

// AllStateful takes all rules of modules for stateful, because of why.
func AllStateful(modules []string, why string) []Stateful {
	var all []Stateful
	for _, m := range modules {
		all = append(all, Stateful{Module: m, Rule: -1, Writes: []string{why}})
	}
	return all
}

// writes is the SSA form of the scanned packages, in which writes to shared memory
// are looked for.
type writes struct {
	fset   *token.FileSet
	prog   *ssa.Program
	run    types.Type                 // of Analyzer.Run, or nil when nothing imports it
	funcAt map[ast.Node]*ssa.Function // by *ast.FuncDecl or *ast.FuncLit
	// inits are the functions that set the variables of the packages.
	inits []*ssa.Function
}

func newWrites(fset *token.FileSet, src *source) *writes {
	w := &writes{fset: fset, prog: ssa.NewProgram(fset, 0), funcAt: map[ast.Node]*ssa.Function{}}
	created := map[*types.Package]bool{}
	var create func(pkgs []*types.Package)
	create = func(pkgs []*types.Package) {
		for _, p := range pkgs {
			if created[p] {
				continue
			}
			created[p] = true
			if !src.packages[p] {
				w.prog.CreatePackage(p, nil, nil, true)
			}
			if pathOf(p) == analysisPath {
				w.run = runType(p)
			}
			create(p.Imports())
		}
	}
	for _, u := range src.units {
		create([]*types.Package{u.Types})
		w.prog.CreatePackage(u.Types, u.Files, u.Info, true)
	}
	for _, u := range src.units {
		pkg := w.prog.Package(u.Types)
		pkg.Build()
		w.inits = append(w.inits, pkg.Func("init"))
		w.index(pkg.Func("init"))
		for _, f := range u.Files {
			for _, d := range f.Decls {
				if d, ok := d.(*ast.FuncDecl); ok {
					if obj, ok := u.Info.Defs[d.Name].(*types.Func); ok {
						if fn := w.prog.FuncValue(obj); fn != nil {
							w.index(fn)
						}
					}
				}
			}
		}
		// An init function that the source declares is no object.
		for _, m := range pkg.Members {
			if fn, ok := m.(*ssa.Function); ok {
				w.index(fn)
			}
		}
	}
	return w
}

// runType is the type of the field Run of analysis.Analyzer.
func runType(analysis *types.Package) types.Type {
	obj := analysis.Scope().Lookup("Analyzer")
	if obj == nil {
		return nil
	}
	st, ok := obj.Type().Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	for f := range st.Fields() {
		if f.Name() == "Run" {
			return f.Type()
		}
	}
	return nil
}

func (w *writes) index(fn *ssa.Function) {
	if syntax := fn.Syntax(); syntax != nil {
		w.funcAt[syntax] = fn
	}
	for _, anon := range fn.AnonFuncs {
		w.index(anon)
	}
}

// depth is how far a value can be from shared memory: at [0] it points there, or is
// a struct that holds such a pointer, at [1] what it points to does, and so on. Each
// has the variables that the memory belongs to, nil for one that is not a variable
// of a package.
type depth [3]map[types.Object]bool

// ruleWrites is the search for the writes of one rule.
type ruleWrites struct {
	*writes
	p *program
	// own are the functions in the regions of p.
	own map[*ssa.Function]bool
	// funcs are what can run while the rule checks a package.
	funcs map[*ssa.Function]bool
	order []*ssa.Function
	// makers are the functions with a closure or a method value of each function.
	makers map[*ssa.Function][]*ssa.MakeClosure
	// taken are the functions that the rule uses as values.
	taken   []*ssa.Function
	values  map[ssa.Value]*depth
	fields  map[*types.Var]*depth
	results map[*ssa.Function][]*depth
	named   []types.Type // of the scanned source that the rule uses
	changed bool
	found   map[place]*accesses
}

// of returns what the rule p does with shared memory while it checks a package.
func (w *writes) of(p *program) map[place]*accesses {
	r := &ruleWrites{
		writes: w, p: p,
		own: map[*ssa.Function]bool{}, funcs: map[*ssa.Function]bool{}, makers: map[*ssa.Function][]*ssa.MakeClosure{},
		values: map[ssa.Value]*depth{}, fields: map[*types.Var]*depth{}, results: map[*ssa.Function][]*depth{},
		found: map[place]*accesses{},
	}
	for obj := range p.seen {
		if tn, ok := obj.(*types.TypeName); ok && p.declares(tn) && !tn.IsAlias() && !types.IsInterface(tn.Type()) {
			r.named = append(r.named, tn.Type())
		}
	}
	r.takeFuncs()
	for _, fn := range r.roots() {
		r.reach(fn)
	}
	for i := 0; i < len(r.order); i++ { // it grows
		r.lead(r.order[i])
	}
	// Only now, since who makes a closure decides whether packages share it.
	for r.changed = true; r.changed; {
		r.changed = false
		for _, fn := range r.order {
			r.follow(fn)
		}
	}
	for _, fn := range r.order {
		r.collect(fn)
	}
	return r.found
}

// takeFuncs finds the functions that the code of the rule, also what makes the
// analyzer, uses as values.
func (r *ruleWrites) takeFuncs() {
	seen := map[*ssa.Function]bool{}
	in := slices.Clone(r.inits)
	for _, reg := range r.p.regions {
		ast.Inspect(reg.node, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.FuncDecl, *ast.FuncLit, *ast.RangeStmt: // the body of a loop over a function
				if fn := r.funcAt[n]; fn != nil && !r.own[fn] {
					r.own[fn] = true
					in = append(in, fn)
				}
			}
			return true
		})
	}
	for _, fn := range in {
		for _, b := range fn.Blocks {
			for _, instr := range b.Instrs {
				mc, isClosure := instr.(*ssa.MakeClosure)
				if isClosure {
					made := mc.Fn.(*ssa.Function)
					r.makers[made] = append(r.makers[made], mc)
				}
				if isClosure && onlyOnce(mc) {
					continue
				}
				for _, op := range operands(instr) {
					if fn, ok := op.(*ssa.Function); ok && !seen[fn] && r.has(fn) && !once(instr) && !callsStatically(instr, fn) {
						seen[fn] = true
						r.taken = append(r.taken, fn)
					}
				}
			}
		}
	}
}

// has reports whether the rule can use fn, a function that its code or that of all
// rules, which sets the variables of the packages, uses as a value.
func (r *ruleWrites) has(fn *ssa.Function) bool {
	if fn.Origin() != nil {
		fn = fn.Origin()
	}
	if fn.Syntax() != nil {
		return r.own[fn]
	}
	return fn.Object() != nil && r.p.seen[origin(fn.Object())] // of a method, made for its value
}

// roots are the functions that the rule can have as the Run of an analyzer.
func (r *ruleWrites) roots() []*ssa.Function {
	var out []*ssa.Function
	if r.run == nil {
		return nil
	}
	for _, reg := range r.p.regions {
		ast.Inspect(reg.node, func(n ast.Node) bool {
			if lit, ok := n.(*ast.FuncLit); ok {
				if fn := r.funcAt[lit]; fn != nil && types.Identical(fn.Signature, r.run) {
					out = append(out, fn)
				}
			}
			return true
		})
	}
	for _, fn := range r.taken {
		if fn.Parent() == nil && types.Identical(plainSignature(fn), r.run) {
			out = append(out, fn)
		}
	}
	return out
}

// plainSignature is the signature of fn as a value.
func plainSignature(fn *ssa.Function) *types.Signature {
	return types.NewSignatureType(nil, nil, nil, fn.Signature.Params(), fn.Signature.Results(), fn.Signature.Variadic())
}

func operands(instr ssa.Instruction) []ssa.Value {
	var out []ssa.Value
	for _, op := range instr.Operands(nil) {
		if op != nil && *op != nil {
			out = append(out, *op)
		}
	}
	return out
}

func callsStatically(instr ssa.Instruction, fn *ssa.Function) bool {
	call, ok := instr.(ssa.CallInstruction)
	return ok && call.Common().Value == fn && !slices.Contains(call.Common().Args, ssa.Value(fn))
}

// once reports whether instr gives a function to package sync, which runs it once
// and has all others wait.
func once(instr ssa.Instruction) bool {
	call, ok := instr.(ssa.CallInstruction)
	if !ok {
		return false
	}
	fn := call.Common().StaticCallee()
	if fn == nil {
		return false
	}
	if o := fn.Origin(); o != nil {
		fn = o
	}
	obj, ok := fn.Object().(*types.Func)
	if !ok || obj.Pkg() == nil || obj.Pkg().Path() != "sync" {
		return false
	}
	switch obj.Name() {
	case "OnceFunc", "OnceValue", "OnceValues":
		return true
	case "Do":
		return typeName(obj.Signature().Recv().Type()) == "Once"
	}
	return false
}

func onlyOnce(mc *ssa.MakeClosure) bool {
	refs := *mc.Referrers()
	return len(refs) > 0 && !slices.ContainsFunc(refs, func(i ssa.Instruction) bool { return !once(i) })
}

func (r *ruleWrites) reach(fn *ssa.Function) {
	if o := fn.Origin(); o != nil {
		fn = o
	}
	if r.funcs[fn] || len(fn.Blocks) == 0 {
		return
	}
	r.funcs[fn] = true
	r.order = append(r.order, fn)
}

// lead reaches what fn can call, or give to others to call.
func (r *ruleWrites) lead(fn *ssa.Function) {
	for _, b := range fn.Blocks {
		for _, instr := range b.Instrs {
			mc, isClosure := instr.(*ssa.MakeClosure)
			if once(instr) || isClosure && onlyOnce(mc) {
				continue
			}
			for _, op := range operands(instr) {
				if f, ok := op.(*ssa.Function); ok {
					r.reach(f)
				}
			}
			switch i := instr.(type) {
			case *ssa.MakeInterface:
				// Code that is not scanned can call each method, such as go/ast that
				// of a visitor.
				for _, m := range r.methods(i.X.Type(), "") {
					r.reach(m)
				}
			case ssa.CallInstruction:
				for _, f := range r.callees(i.Common()) {
					r.reach(f)
				}
			}
		}
	}
}

// follow takes what is known of the values of fn one step further. The functions that
// can run are known.
func (r *ruleWrites) follow(fn *ssa.Function) {
	for i, v := range fn.FreeVars {
		// A closure that is made while the rule checks a package is made again for the
		// next one. All packages share any other, and so what it refers to.
		makers := r.makers[fn]
		if !slices.ContainsFunc(makers, func(mc *ssa.MakeClosure) bool { return !r.funcs[mc.Parent()] }) {
			for _, mc := range makers {
				r.join(v, r.depthOf(mc.Bindings[i]))
			}
			continue
		}
		r.join(v, &depth{{nil: true}})
	}
	for _, b := range fn.Blocks {
		for _, instr := range b.Instrs {
			r.instr(fn, instr)
		}
	}
}

func (r *ruleWrites) instr(fn *ssa.Function, instr ssa.Instruction) {
	switch i := instr.(type) {
	case *ssa.Store:
		r.put(i.Addr, r.depthOf(i.Val))
	case *ssa.MapUpdate:
		r.put(i.Map, r.depthOf(i.Key))
		r.put(i.Map, r.depthOf(i.Value))
	case *ssa.Return:
		results := r.results[fn]
		if results == nil {
			for range i.Results {
				results = append(results, &depth{})
			}
			r.results[fn] = results
		}
		for n, v := range i.Results {
			r.add(results[n], r.depthOf(v))
		}
	case *ssa.FieldAddr:
		r.join(i, r.depthOf(i.X))
		if f := r.fields[fieldOf(i.X.Type(), i.Field)]; f != nil {
			r.join(i, f.held())
		}
	case *ssa.Field:
		r.join(i, r.depthOf(i.X))
		if f := r.fields[fieldOf(i.X.Type(), i.Field)]; f != nil {
			r.join(i, f)
		}
	case *ssa.UnOp:
		if i.Op == token.MUL {
			r.join(i, r.depthOf(i.X).loaded())
		}
	case *ssa.Lookup:
		r.join(i, r.depthOf(i.X).loaded())
	case *ssa.Next:
		r.join(i, r.depthOf(i.Iter).loaded())
	case *ssa.IndexAddr:
		r.join(i, r.depthOf(i.X))
	case *ssa.Index:
		r.join(i, r.depthOf(i.X))
	case *ssa.Slice:
		r.join(i, r.depthOf(i.X))
	case *ssa.Range:
		r.join(i, r.depthOf(i.X))
	case *ssa.ChangeType:
		r.join(i, r.depthOf(i.X))
	case *ssa.ChangeInterface:
		r.join(i, r.depthOf(i.X))
	case *ssa.Convert:
		r.join(i, r.depthOf(i.X))
	case *ssa.MultiConvert:
		r.join(i, r.depthOf(i.X))
	case *ssa.SliceToArrayPointer:
		r.join(i, r.depthOf(i.X))
	case *ssa.TypeAssert:
		r.join(i, r.depthOf(i.X))
	case *ssa.Phi:
		for _, e := range i.Edges {
			r.join(i, r.depthOf(e))
		}
	case *ssa.Extract:
		if call, ok := i.Tuple.(*ssa.Call); ok {
			for _, callee := range r.callees(call.Common()) {
				if results := r.results[callee]; i.Index < len(results) {
					r.join(i, results[i.Index])
				}
			}
		}
		r.join(i, r.depthOf(i.Tuple))
	case *ssa.MakeInterface:
		r.join(i, r.depthOf(i.X))
		for _, m := range r.methods(i.X.Type(), "") {
			r.join(m.Params[0], r.depthOf(i.X))
		}
	case ssa.CallInstruction:
		r.call(i)
	}
}

func (r *ruleWrites) call(call ssa.CallInstruction) {
	c := call.Common()
	if b, ok := c.Value.(*ssa.Builtin); ok {
		switch b.Name() {
		case "copy":
			r.put(c.Args[0], r.depthOf(c.Args[1]).loaded())
		case "append":
			// The new elements go to memory of its own, but for one with room left.
			for _, a := range c.Args {
				r.join(call.Value(), r.depthOf(a).loaded().held())
			}
		}
		return
	}
	callees := r.callees(c)
	args := arguments(c)
	for _, fn := range callees {
		// A value of a method has its receiver among the free variables.
		for i := 0; i < min(len(args), len(fn.Params)); i++ {
			r.join(fn.Params[i], r.depthOf(args[i]))
		}
		if v := call.Value(); v != nil {
			if results := r.results[fn]; len(results) == 1 {
				r.join(v, results[0])
			}
		}
	}
	if len(callees) > 0 {
		return
	}
	// What a method of a shared value returns can be a part of it, as of a sync.Map.
	// A sync.Pool gives a value to one user at a time.
	if fn, name := outside(c); fn != nil && call.Value() != nil && fn.Signature().Recv() != nil && name != "sync.Pool.Get" {
		r.join(call.Value(), r.depthOf(args[0]))
	}
}

// outside is the function or method that c calls, which is not in scanned source, and
// its full name, or nil when nothing says which it is.
func outside(c *ssa.CallCommon) (fn *types.Func, name string) {
	if c.IsInvoke() {
		fn = c.Method
	} else if f := c.StaticCallee(); f != nil {
		if o := f.Origin(); o != nil {
			f = o
		}
		fn, _ = f.Object().(*types.Func)
	}
	if fn == nil || fn.Pkg() == nil {
		return nil, ""
	}
	recv := fn.Signature().Recv()
	if recv == nil {
		return fn, fn.Pkg().Path() + "." + fn.Name()
	}
	t := recv.Type()
	if c.IsInvoke() { // the interface can have the method from another one
		t = c.Value.Type()
	}
	path := fn.Pkg().Path()
	if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() != nil {
		path = n.Obj().Pkg().Path()
	}
	return fn, path + "." + typeName(t) + "." + fn.Name()
}

// mutated is the number of the argument that c, a call out of the scanned source,
// writes to, or -1.
func mutated(c *ssa.CallCommon) int {
	if fn, name := outside(c); fn != nil {
		if arg, ok := mutates[name]; ok {
			return arg
		}
	}
	return -1
}

// callees are the scanned functions that c can call.
func (r *ruleWrites) callees(c *ssa.CallCommon) []*ssa.Function {
	if c.IsInvoke() {
		var out []*ssa.Function
		iface, _ := c.Value.Type().Underlying().(*types.Interface)
		for _, t := range r.named {
			// A generic type may implement it with some type arguments.
			if n, ok := t.(*types.Named); ok && n.TypeParams() == nil && iface != nil && !types.Implements(types.NewPointer(t), iface) {
				continue
			}
			out = append(out, r.methods(t, c.Method.Name())...)
		}
		return out
	}
	if fn := c.StaticCallee(); fn != nil {
		if o := fn.Origin(); o != nil {
			fn = o
		}
		if len(fn.Blocks) == 0 {
			return nil
		}
		return []*ssa.Function{fn}
	}
	var out []*ssa.Function
	for _, fn := range r.taken {
		if len(fn.Blocks) > 0 && types.Identical(plainSignature(fn), c.Signature()) {
			out = append(out, fn)
		}
	}
	return out
}

// methods returns the methods of t, those called name or all, that are in scanned
// source.
func (r *ruleWrites) methods(t types.Type, name string) []*ssa.Function {
	t = types.Unalias(t)
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if types.IsInterface(t) {
		return nil
	}
	var out []*ssa.Function
	for sel := range types.NewMethodSet(types.NewPointer(t)).Methods() {
		obj, ok := sel.Obj().(*types.Func)
		if !ok || name != "" && obj.Name() != name || !r.p.packages[obj.Pkg()] {
			continue
		}
		if fn := r.prog.FuncValue(obj.Origin()); fn != nil && len(fn.Blocks) > 0 && len(fn.Params) > 0 {
			out = append(out, fn)
		}
	}
	return out
}

// fieldOf is the declaration of the field number i of t, a struct or a pointer to one.
func fieldOf(t types.Type, i int) *types.Var {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	if st, ok := t.Underlying().(*types.Struct); ok {
		return st.Field(i).Origin()
	}
	return nil
}

// depthOf returns what is known of v.
func (r *ruleWrites) depthOf(v ssa.Value) *depth {
	if g, ok := v.(*ssa.Global); ok {
		return &depth{{g.Object(): true}}
	}
	if d := r.values[v]; d != nil {
		return d
	}
	return &depth{}
}

// loaded is d for what a value of d points to.
func (d *depth) loaded() *depth {
	first := maps.Clone(d[0])
	if first == nil {
		first = map[types.Object]bool{}
	}
	maps.Copy(first, d[1])
	return &depth{first, d[2]}
}

// held is d for what points to a value of d.
func (d *depth) held() *depth { return &depth{nil, d[0], d[1]} }

// join adds d to what is known of v.
func (r *ruleWrites) join(v ssa.Value, d *depth) {
	if v == nil || !leads(v.Type(), map[types.Type]bool{}) {
		return
	}
	to := r.values[v]
	if to == nil {
		to = &depth{}
		r.values[v] = to
	}
	r.add(to, d)
}

func (r *ruleWrites) add(to, d *depth) {
	for i, from := range d {
		for obj := range from {
			if !to[i][obj] {
				if to[i] == nil {
					to[i] = map[types.Object]bool{}
				}
				to[i][obj] = true
				r.changed = true
			}
		}
	}
}

// put records that a value of d is stored at addr, or in the map addr.
func (r *ruleWrites) put(addr ssa.Value, d *depth) {
	d = d.held()
	for {
		if f, ok := addr.(*ssa.FieldAddr); ok {
			// By field: a struct often holds the state next to what belongs to one
			// package, and all its fields as one would count both.
			key := fieldOf(f.X.Type(), f.Field)
			if r.fields[key] == nil {
				r.fields[key] = &depth{}
			}
			r.add(r.fields[key], &depth{d[1], d[2]})
			return
		}
		r.join(addr, d)
		switch v := addr.(type) {
		case *ssa.IndexAddr:
			addr = v.X
		case *ssa.Slice:
			addr = v.X
		case *ssa.ChangeType:
			addr = v.X
		case *ssa.UnOp:
			if v.Op != token.MUL {
				return
			}
			addr, d = v.X, d.held()
		default:
			return
		}
	}
}

// leads reports whether a value of type t can lead to memory that others see.
func leads(t types.Type, seen map[types.Type]bool) bool {
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() == types.UnsafePointer
	case *types.Struct:
		for f := range u.Fields() {
			if leads(f.Type(), seen) {
				return true
			}
		}
		return false
	case *types.Array:
		return leads(u.Elem(), seen)
	case *types.Tuple:
		for v := range u.Variables() {
			if leads(v.Type(), seen) {
				return true
			}
		}
		return false
	}
	return true
}

// mutates has the functions and methods outside the scanned source that write to
// what they are given, with the number of that argument, the receiver being 0.
var mutates = func() map[string]int {
	m := map[string]int{"encoding/json.Unmarshal": 1, "encoding/json.Decoder.Decode": 1}
	for path, names := range map[string][]string{
		"sort":           {"Float64s", "Ints", "Slice", "SliceStable", "Sort", "Stable", "Strings"},
		"slices":         {"Compact", "CompactFunc", "Delete", "DeleteFunc", "Insert", "Replace", "Reverse", "Sort", "SortFunc", "SortStableFunc"},
		"maps":           {"Copy", "DeleteFunc", "Insert"},
		"container/heap": {"Fix", "Init", "Pop", "Push", "Remove"},
		"container/list": {"List.Init", "List.InsertAfter", "List.InsertBefore", "List.MoveAfter", "List.MoveBefore", "List.MoveToBack", "List.MoveToFront", "List.PushBack", "List.PushBackList", "List.PushFront", "List.PushFrontList", "List.Remove"},
		"strings":        {"Builder.Grow", "Builder.Reset", "Builder.Write", "Builder.WriteByte", "Builder.WriteRune", "Builder.WriteString"},
		"bytes":          {"Buffer.Grow", "Buffer.Next", "Buffer.Read", "Buffer.ReadByte", "Buffer.ReadBytes", "Buffer.ReadFrom", "Buffer.ReadRune", "Buffer.ReadString", "Buffer.Reset", "Buffer.Truncate", "Buffer.Write", "Buffer.WriteByte", "Buffer.WriteRune", "Buffer.WriteString", "Buffer.WriteTo"},
		"bufio":          {"Writer.Flush", "Writer.Reset", "Writer.Write", "Writer.WriteByte", "Writer.WriteRune", "Writer.WriteString"},
		"flag":           {"FlagSet.Parse", "FlagSet.Set"},
		"hash":           {"Hash.Reset", "Hash.Write"},
		"math/rand":      {"Rand.Float64", "Rand.Int", "Rand.Int63", "Rand.Intn", "Rand.Perm", "Rand.Seed", "Rand.Shuffle"},
		typeutilPath:     {"Map.Delete", "Map.Set"},
	} {
		for _, name := range names {
			m[path+"."+name] = 0
		}
	}
	return m
}()
