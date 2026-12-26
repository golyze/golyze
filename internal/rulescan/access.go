package rulescan

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"

	"golang.org/x/tools/go/ssa"
)

// place is a part of the memory that packages share.
type place struct {
	// of is the variable of a package that leads there, or nil when what makes the
	// analyzer has the memory.
	of types.Object
	// part is that variable or a field, or the type of what holds the part as a
	// string: a map, a slice, or what a pointer points to.
	part any
}

// accesses are those of one rule to a place.
type accesses struct {
	writes map[string]bool // where, with what
	// locks are the mutexes that every access holds, by the variable or the field
	// that each is in.
	locks locks
}

// locks has whether each lock that is held keeps readers out too. It is nil where
// nothing is known yet, and empty for none.
type locks map[types.Object]bool

// both are the locks held in l and in m.
func (l locks) both(m locks) locks {
	if l == nil {
		return m
	}
	if m == nil {
		return l
	}
	out := locks{}
	for obj, alone := range l {
		if other, ok := m[obj]; ok {
			out[obj] = alone && other
		}
	}
	return out
}

// guarded reports whether one lock was held for each access, and kept readers out
// of each write, which note sees to.
func (a *accesses) guarded() bool { return len(a.locks) > 0 }

// note records an access of instr by way of v to parts of shared memory.
func (r *ruleWrites) note(instr ssa.Instruction, v ssa.Value, parts []any, write bool, held locks) {
	held = maps.Clone(held)
	if write {
		// A lock for readers does not guard a write.
		maps.DeleteFunc(held, func(_ types.Object, alone bool) bool { return !alone })
	}
	for obj := range r.depthOf(v)[0] {
		for _, part := range parts {
			at := place{obj, part}
			a := r.found[at]
			if a == nil {
				a = &accesses{writes: map[string]bool{}}
				r.found[at] = a
			}
			a.locks = a.locks.both(held)
			if write {
				a.writes[r.line(instr, obj)] = true
			}
		}
	}
}

// line says where and to what instr writes.
func (r *ruleWrites) line(instr ssa.Instruction, obj types.Object) string {
	pos := instr.Pos()
	if !pos.IsValid() {
		pos = instr.Parent().Pos()
	}
	what := "writes to memory that the runs on all packages share"
	if obj != nil {
		what = fmt.Sprintf("writes to the package variable %s", obj.Name())
	}
	at := r.fset.PositionFor(pos, false)
	return fmt.Sprintf("%s:%d: %s", at.Filename, at.Line, what)
}

// collect notes the accesses of fn to shared memory, with the locks it holds. It
// looks at one function at a time, so what a caller holds is not seen.
func (r *ruleWrites) collect(fn *ssa.Function) {
	in := map[*ssa.BasicBlock]locks{fn.Blocks[0]: {}}
	run := func(b *ssa.BasicBlock, look func(ssa.Instruction, locks)) locks {
		held := maps.Clone(in[b])
		for _, instr := range b.Instrs {
			look(instr, held)
			r.lock(instr, held)
		}
		return held
	}
	for changed := true; changed; {
		changed = false
		for _, b := range fn.Blocks {
			if in[b] == nil {
				continue
			}
			out := run(b, func(ssa.Instruction, locks) {})
			for _, next := range b.Succs {
				if both := in[next].both(out); in[next] == nil || !maps.Equal(both, in[next]) {
					in[next] = maps.Clone(both)
					changed = true
				}
			}
		}
	}
	for _, b := range fn.Blocks {
		if in[b] == nil { // only a panic leads here
			in[b] = locks{}
		}
		run(b, r.access)
	}
}

// lock follows a call of a method of a mutex. A deferred one comes at the end.
func (r *ruleWrites) lock(instr ssa.Instruction, held locks) {
	call, ok := instr.(*ssa.Call)
	if !ok || call.Call.StaticCallee() == nil || len(call.Call.Args) != 1 {
		return
	}
	fn, ok := call.Call.StaticCallee().Object().(*types.Func)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "sync" || fn.Signature().Recv() == nil {
		return
	}
	if t := typeName(fn.Signature().Recv().Type()); t != "Mutex" && t != "RWMutex" {
		return
	}
	mutex := call.Call.Args[0]
	var obj types.Object
	switch m := mutex.(type) {
	case *ssa.Global:
		obj = m.Object()
	case *ssa.FieldAddr:
		obj = fieldOf(m.X.Type(), m.Field)
	}
	// One that is made for a package keeps no other package out.
	if obj == nil || len(r.depthOf(mutex)[0]) == 0 {
		return
	}
	switch fn.Name() {
	case "Lock":
		held[obj] = true
	case "RLock":
		held[obj] = false
	case "Unlock", "RUnlock":
		delete(held, obj)
	}
}

// access notes what instr reads and writes.
func (r *ruleWrites) access(instr ssa.Instruction, held locks) {
	switch i := instr.(type) {
	case *ssa.Store:
		r.note(i, i.Addr, pointed(i.Addr), true, held)
	case *ssa.UnOp:
		if i.Op == token.MUL {
			r.note(i, i.X, pointed(i.X), false, held)
		}
	case *ssa.MapUpdate:
		r.note(i, i.Map, content(i.Map), true, held)
	case *ssa.Lookup:
		r.note(i, i.X, content(i.X), false, held)
	case *ssa.Next:
		if loop, ok := i.Iter.(*ssa.Range); ok {
			r.note(i, loop.X, content(loop.X), false, held)
		}
	case ssa.CallInstruction:
		c := i.Common()
		written := -1
		if b, ok := c.Value.(*ssa.Builtin); ok {
			switch b.Name() {
			case "copy", "delete", "clear":
				written = 0
			}
		} else if len(r.callees(c)) > 0 {
			return // noted there
		} else {
			written = mutated(c)
		}
		for n, arg := range arguments(c) {
			r.note(i, arg, content(arg), n == written, held)
		}
	}
}

// pointed are the parts at the address v.
func pointed(v ssa.Value) []any {
	var out []any
	t := v.Type().Underlying().(*types.Pointer).Elem()
	switch a := v.(type) {
	case *ssa.Global:
		out = append(out, a.Object())
	case *ssa.FieldAddr:
		out = append(out, fieldOf(a.X.Type(), a.Field))
	case *ssa.IndexAddr:
		out = append(out, "elements "+types.TypeString(t, nil))
	default:
		out = append(out, "value "+types.TypeString(t, nil))
	}
	if st, ok := t.Underlying().(*types.Struct); ok {
		for f := range st.Fields() {
			out = append(out, f.Origin())
		}
	}
	return out
}

// content are the parts that a function given v can look at.
func content(v ssa.Value) []any {
	if i, ok := v.(*ssa.MakeInterface); ok {
		v = i.X
	}
	switch t := v.Type().Underlying().(type) {
	case *types.Pointer:
		return pointed(v)
	case *types.Slice:
		return []any{"elements " + types.TypeString(t.Elem(), nil)}
	case *types.Map:
		return []any{types.TypeString(t, nil)}
	}
	return []any{"value " + types.TypeString(v.Type(), nil)}
}

// arguments are those of c, with the receiver first.
func arguments(c *ssa.CallCommon) []ssa.Value {
	if c.IsInvoke() {
		return append([]ssa.Value{c.Value}, c.Args...)
	}
	return c.Args
}
