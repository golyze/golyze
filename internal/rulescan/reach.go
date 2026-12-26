package rulescan

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// region is source that can run: a declaration, or a call in the initial
// value of a variable that nothing refers to.
type region struct {
	unit *check.Unit
	node ast.Node
}

// program finds what of the scanned packages the rules can run. A published
// analyzer often shares its package, or a package it imports, with a command
// that loads packages and reads files, and none of that runs in golyze.
//
// It goes by name. What a declaration that can run refers to can run too, and
// with a type all its methods, since an interface or reflection can call them.
type program struct {
	*source
	seen    map[types.Object]bool
	regions []region
	placed  map[ast.Node]bool
	// own are the variables of packages that the rules use, not only what
	// runs before them, and that can hold a string.
	own []types.Object
}

// source indexes the declarations of the scanned packages.
type source struct {
	units   map[*load.Package]*check.Unit
	decls   map[types.Object][]region // package-level objects and methods
	methods map[types.Object][]types.Object
	// packages are those whose source is scanned.
	packages map[*types.Package]bool
	// embeds are the variables that can hold a file: go:embed is in a comment,
	// but needs an import of its own.
	embeds map[types.Object]bool
	// starts are what runs before any rule does.
	starts []start
}

// start is an init function, or a call in the initial value of a variable, with
// the variables of packages that it can use.
type start struct {
	regions []region
	uses    []types.Object
}

// newSource indexes units.
func newSource(units map[*load.Package]*check.Unit) *source {
	s := &source{units: units, decls: map[types.Object][]region{}, methods: map[types.Object][]types.Object{}, packages: map[*types.Package]bool{}, embeds: map[types.Object]bool{}}
	var starts [][]region
	for _, u := range units {
		s.packages[u.Types] = true
		for _, f := range u.Files {
			embedding := slices.ContainsFunc(f.Imports, func(i *ast.ImportSpec) bool { return i.Path.Value == `"embed"` || i.Path.Value == "`embed`" })
			for _, d := range f.Decls {
				switch d := d.(type) {
				case *ast.FuncDecl:
					if d.Recv == nil && d.Name.Name == "init" {
						starts = append(starts, []region{{u, d}})
					}
					obj := u.Info.Defs[d.Name]
					if obj == nil {
						continue
					}
					s.decls[obj] = append(s.decls[obj], region{u, d})
					if tn := receiver(obj); tn != nil {
						s.methods[tn] = append(s.methods[tn], obj)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						var names []*ast.Ident
						switch spec := spec.(type) {
						case *ast.TypeSpec:
							names = []*ast.Ident{spec.Name}
						case *ast.ValueSpec:
							names = spec.Names
							if d.Tok == token.VAR {
								for _, v := range spec.Values {
									// Apart, since each can only set variables for the others: Analyzers
									// often calls one function for each rule.
									for _, call := range s.calls(u, v) {
										starts = append(starts, []region{call})
									}
								}
							}
						}
						for _, n := range names {
							if obj := u.Info.Defs[n]; obj != nil {
								s.decls[obj] = append(s.decls[obj], region{u, spec})
								if v, ok := spec.(*ast.ValueSpec); ok && len(v.Values) == 0 && embedding {
									s.embeds[obj] = true
								}
							}
						}
					}
				}
			}
		}
	}
	for _, regions := range starts {
		p := &program{source: s, seen: map[types.Object]bool{}, placed: map[ast.Node]bool{}}
		for _, r := range regions {
			p.run(r)
		}
		s.starts = append(s.starts, start{regions, p.variables()})
	}
	return s
}

// eachRule returns where each rule of the package u starts, in the order of the
// variable Analyzers, or all its declarations together when its rules are not listed
// one by one there.
func eachRule(u *check.Unit) (starts [][]region, listed bool) {
	var all []region
	var each [][]region
	keyed := false
	for _, f := range u.Files {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				all = append(all, region{u, d})
				continue
			}
			for _, spec := range g.Specs {
				all = append(all, region{u, spec})
				v, ok := spec.(*ast.ValueSpec)
				if !ok || len(v.Names) != 1 || v.Names[0].Name != "Analyzers" || len(v.Values) != 1 {
					continue
				}
				if lit, ok := v.Values[0].(*ast.CompositeLit); ok {
					for _, e := range lit.Elts {
						if _, ok := e.(*ast.KeyValueExpr); ok { // out of order
							keyed = true
						}
						each = append(each, []region{{u, e}})
					}
				}
			}
		}
	}
	// Another use of the variable can add a rule to it.
	analyzers := u.Types.Scope().Lookup("Analyzers")
	for _, obj := range u.Info.Uses {
		if obj == analyzers {
			each = nil
		}
	}
	if each == nil || keyed {
		return [][]region{all}, false
	}
	return each, true
}

// programs returns what the rules of roots can run, each rule on its own: what
// one does with a function that others use too says nothing about them. Rules
// that use the same variable of a package stay together.
func (s *source) programs(roots []*check.Unit) []*program {
	var starts [][]region
	for _, u := range roots {
		each, _ := eachRule(u)
		starts = append(starts, each...)
	}
	for {
		progs := make([]*program, len(starts))
		by := map[types.Object]int{}
		merged := -1
		for i, regions := range starts {
			progs[i] = newProgram(s, regions)
			for _, obj := range progs[i].own {
				if first, ok := by[obj]; !ok {
					by[obj] = i
				} else if merged < 0 {
					starts[first] = append(starts[first], regions...)
					merged = i
				}
			}
			if merged >= 0 {
				break
			}
		}
		if merged < 0 {
			return progs
		}
		starts = slices.Delete(starts, merged, merged+1)
	}
}

func (s *source) declares(obj types.Object) bool {
	_, ok := s.decls[obj]
	return ok
}

// closed are the packages whose structs keep nothing that a rule gives them
// for another rule.
var closed = set("go/ast", "go/token", "go/types", "golang.org/x/tools/go/analysis", "regexp", "time")

// carries reports whether a rule can pass a string to another one in a
// variable of type t.
func (s *source) carries(t types.Type, seen map[types.Type]bool) bool {
	t = types.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	if n, ok := t.(*types.Named); ok && n.Obj().Pkg() != nil && !s.packages[n.Obj().Pkg()] {
		if _, ok := n.Underlying().(*types.Struct); ok {
			path := n.Obj().Pkg().Path()
			return !closed[path] && (path != "sync" || n.Obj().Name() == "Map" || n.Obj().Name() == "Pool")
		}
	}
	switch u := t.Underlying().(type) {
	case *types.Struct:
		for v := range u.Fields() {
			if s.carries(v.Type(), seen) {
				return true
			}
		}
		return false
	case *types.Pointer:
		return s.carries(u.Elem(), seen)
	case *types.Slice:
		return s.carries(u.Elem(), seen)
	case *types.Array:
		return s.carries(u.Elem(), seen)
	case *types.Map:
		return s.carries(u.Key(), seen) || s.carries(u.Elem(), seen)
	case *types.Basic:
		return u.Info()&types.IsString != 0
	}
	return true
}

// newProgram returns what runs from the regions on, and what runs before and
// uses a variable that they use too. The rest of what runs before can tell
// them nothing.
func newProgram(s *source, from []region) *program {
	p := &program{source: s, seen: map[types.Object]bool{}, placed: map[ast.Node]bool{}}
	for _, r := range from {
		p.run(r)
	}
	for _, v := range p.variables() {
		if s.carries(v.Type(), map[types.Type]bool{}) {
			p.own = append(p.own, v)
		}
	}
	left := slices.Clone(s.starts)
	for {
		n := len(left)
		left = slices.DeleteFunc(left, func(st start) bool {
			if !slices.ContainsFunc(st.uses, func(obj types.Object) bool { return p.seen[obj] }) {
				return false
			}
			for _, r := range st.regions {
				p.run(r)
			}
			return true
		})
		if len(left) == n {
			return p
		}
	}
}

// variables returns the variables of the scanned packages that p uses.
func (p *program) variables() []types.Object {
	var out []types.Object
	for obj := range p.seen {
		if v, ok := obj.(*types.Var); ok && p.declares(v) {
			out = append(out, v)
		}
	}
	return out
}

// calls returns the calls that the initial value e of a variable makes when
// the program starts. They matter also when nothing refers to the variable,
// because the source they call can set another one. A function of a package
// that is not scanned sets none, but can call what it is given.
func (s *source) calls(u *check.Unit, e ast.Expr) []region {
	var out []region
	ast.Inspect(e, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || u.Info.Types[call.Fun].IsType() || u.Info.Types[call.Fun].IsBuiltin() {
			return true
		}
		if fn := callee(u.Info, call); fn != nil && fn.Pkg() != nil && standard(u, fn.Pkg().Path()) {
			if !slices.ContainsFunc(call.Args, func(a ast.Expr) bool { t := u.Info.TypeOf(a); return t == nil || !plain(t) }) {
				return true
			}
		}
		out = append(out, region{u, call})
		return false
	})
	return out
}

// standard reports whether path, which u imports, is of the standard library.
func standard(u *check.Unit, path string) bool {
	return slices.ContainsFunc(u.Pkg.Imports, func(p *load.Package) bool { return p.PkgPath == path && p.Standard })
}

// plain reports whether a value of type t holds no code that a function
// given it could call.
func plain(t types.Type) bool {
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Kind() != types.UnsafePointer && types.NewMethodSet(t).Len() == 0
}

func (p *program) reach(obj types.Object) {
	obj = origin(obj)
	if p.seen[obj] {
		return
	}
	p.seen[obj] = true
	for _, r := range p.decls[obj] {
		p.run(r)
	}
	for _, m := range p.methods[obj] {
		p.reach(m)
	}
}

func (p *program) run(r region) {
	if p.placed[r.node] {
		return
	}
	p.placed[r.node] = true
	p.regions = append(p.regions, r)
	ast.Inspect(r.node, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			for _, obj := range []types.Object{r.unit.Info.Uses[id], r.unit.Info.Defs[id]} {
				if obj != nil {
					p.reach(obj)
				}
			}
		}
		return true
	})
}

// origin is the declared object of an instantiated one.
func origin(obj types.Object) types.Object {
	switch o := obj.(type) {
	case *types.Func:
		return o.Origin()
	case *types.Var:
		return o.Origin()
	}
	return obj
}

// receiver is the name of the type that the method obj is declared on.
func receiver(obj types.Object) types.Object {
	fn, ok := obj.(*types.Func)
	if !ok || fn.Signature().Recv() == nil {
		return nil
	}
	t := types.Unalias(fn.Signature().Recv().Type())
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.Origin().Obj()
	}
	return nil
}

// callee is the function or method that call names, or nil for a value of a
// function type. It can be a method of an interface.
func callee(info *types.Info, call *ast.CallExpr) *types.Func {
	id := name(call.Fun)
	if id == nil {
		return nil
	}
	fn, _ := info.Uses[id].(*types.Func)
	if fn == nil {
		return nil
	}
	return fn.Origin()
}

// name is the identifier that e, the function of a call, ends with.
func name(e ast.Expr) *ast.Ident {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return e
	case *ast.SelectorExpr:
		return e.Sel
	case *ast.IndexExpr:
		return name(e.X)
	case *ast.IndexListExpr:
		return name(e.X)
	}
	return nil
}
