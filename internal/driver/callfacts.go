package driver

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/analysis/passes/ctrlflow"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/ssa"

	"github.com/golyze/golyze/internal/importuse"
	"github.com/golyze/golyze/internal/load"
	"github.com/golyze/golyze/internal/partssa"
)

// entryPerFunction has, by fact type, the analyzers with one fact about a package: a map
// that has an entry for each function, by its name in go/ssa, that comes from its body
// and the entries of the functions that it calls. They look up only functions that the
// analyzed package calls. So of a package in another module, golyze fills the map with
// those that the package refers to, and a new entry about a function of the main module
// has only the packages checked again that refer to it (entryDigests). Of a function that
// takes or returns a context, whose signature tells enough, they make no entry.
//
// contextcheck (checked with v1.1.6) says whether a function should take a context.
var entryPerFunction = map[string]bool{"github.com/kkHAIKE/contextcheck.ctxFact": true}

// AddEntryPerFunction treats the analyzers with fact like those of entryPerFunction until
// undo is called. It is for tests.
func AddEntryPerFunction(fact analysis.Fact) (undo func()) {
	t := factType(&analysis.Analyzer{FactTypes: []analysis.Fact{fact}})
	depTiers[t], entryPerFunction[t] = depSkip, true
	return func() {
		delete(depTiers, t)
		delete(entryPerFunction, t)
	}
}

func hasEntries(a *analysis.Analyzer) bool { return entryPerFunction[factType(a)] }

// lacksImport reports whether a makes no fact about p, for want of an import.
func lacksImport(a *analysis.Analyzer, p *load.Package) bool {
	path := needsImport[factType(a)]
	return path != "" && p.Import(path) == nil
}

// callFacts has the entries for the functions of one package.
type callFacts struct {
	mu sync.Mutex
	// done has the functions that were looked at, with a fact of one entry or nil.
	done map[*types.Func]analysis.Fact
}

// askCalls answers with the fact of a about on, for the functions that n refers to.
func (n *node) askCalls(a *analysis.Analyzer, on *node, want analysis.Fact) (analysis.Fact, bool) {
	n.mu.Lock()
	if n.asks == nil {
		n.asks = map[*load.Package]bool{}
	}
	n.asks[on.unit.Pkg] = true
	if n.callsTo == nil {
		n.callsTo = sync.OnceValue(func() map[*types.Package][]*types.Func { return calledIn(n.unit.Info) })
		n.callFacts = map[*node]func() analysis.Fact{}
	}
	get := n.callFacts[on]
	if get == nil {
		get = sync.OnceValue(func() analysis.Fact { return n.onDemand.callFact(a, on, n.callsTo()[on.unit.Types], want) })
		n.callFacts[on] = get
	}
	n.mu.Unlock()
	f := get()
	return f, f != nil
}

// calledIn lists the functions of each package that info refers to and that can have an
// entry.
func calledIn(info *types.Info) map[*types.Package][]*types.Func {
	out, seen := map[*types.Package][]*types.Func{}, map[*types.Func]bool{}
	for _, obj := range info.Uses {
		// An instance of a generic function belongs to no package in go/ssa.
		if fn, ok := obj.(*types.Func); ok && !seen[fn] && fn.Pkg() != nil && declaredWithoutContext(fn) && !isGeneric(fn) {
			seen[fn] = true
			out[fn.Pkg()] = append(out[fn.Pkg()], fn)
		}
	}
	return out
}

func isGeneric(fn *types.Func) bool {
	sig := fn.Origin().Signature()
	return sig.TypeParams().Len()+sig.RecvTypeParams().Len() > 0
}

// declaredWithoutContext reports whether fn may have an entry.
func declaredWithoutContext(fn *types.Func) bool {
	sig := fn.Signature()
	if sig.Recv() != nil && types.IsInterface(sig.Recv().Type()) {
		return false
	}
	for _, vars := range []*types.Tuple{sig.Params(), sig.Results()} {
		for v := range vars.Variables() {
			if isContext(v.Type()) {
				return false
			}
		}
	}
	return true
}

func isContext(t types.Type) bool {
	if p, ok := types.Unalias(t).(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Name() == "Context" && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == "context"
}

// callFact joins the entries of fns.
func (d *onDemand) callFact(a *analysis.Analyzer, on *node, fns []*types.Func, want analysis.Fact) analysis.Fact {
	p := on.unit.Pkg
	if len(fns) == 0 || lacksImport(a, p) {
		return nil
	}
	t := reflect.TypeOf(want).Elem()
	all := reflect.MakeMap(t)
	asked := false
	var kept map[string]analysis.Fact
	if d.question(a, on, fns[0], want) != "" {
		kept = d.answersOf(on).kept
	}
	for _, fn := range fns {
		f, ok := d.answered(a, on, fn, want, func() (analysis.Fact, bool) {
			if !asked {
				asked = true
				d.findCalls(a, on, slices.DeleteFunc(slices.Clone(fns), func(fn *types.Func) bool {
					_, ok := kept[d.question(a, on, fn, want)]
					return ok
				}))
			}
			f := on.callsOf().get(fn)
			return f, f != nil
		})
		if ok {
			for k, v := range reflect.ValueOf(f).Elem().Seq2() {
				all.SetMapIndex(k, v)
			}
		}
	}
	if all.Len() == 0 {
		return nil
	}
	out := reflect.New(t)
	out.Elem().Set(all)
	return out.Interface().(analysis.Fact)
}

func (n *node) callsOf() *callFacts {
	st := n.askedOf()
	st.callsOnce.Do(func() { st.calls = &callFacts{done: map[*types.Func]analysis.Fact{}} })
	return st.calls
}

func (c *callFacts) get(fn *types.Func) analysis.Fact {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.done[fn]
}

// findCalls runs a on fns, together with the functions of the package that they
// call. The lock is held meanwhile. That cannot end in a deadlock, as what this waits for
// are packages below on.
func (d *onDemand) findCalls(a *analysis.Analyzer, on *node, fns []*types.Func) {
	c := on.callsOf()
	c.mu.Lock()
	defer c.mu.Unlock()
	pkg := on.unit.Types
	in := map[*types.Func][]*types.Func{} // with what each refers to
	var files []*ast.File
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Scopes: map[ast.Node]*types.Scope{},
		Instances: map[*ast.Ident]types.Instance{}, FileVersions: map[*ast.File]string{},
	}
	queue := slices.Clone(fns)
	for len(queue) > 0 {
		fn := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		// go/ssa makes the body of an instance from that of the generic function, so
		// a looks at it again wherever the package calls it.
		if _, done := c.done[fn]; done && !isGeneric(fn) {
			continue
		} else if _, ok := in[fn]; ok {
			continue
		}
		in[fn] = nil
		if !isGeneric(fn) {
			c.done[fn] = nil
		}
		f, err := d.function(on, fn)
		if err != nil {
			continue // it has no body
		}
		file := *f.File
		file.Decls = []ast.Decl{d.documented(on, f.Decl)}
		files = append(files, &file)
		maps.Copy(info.Types, f.Info.Types)
		maps.Copy(info.Defs, f.Info.Defs)
		maps.Copy(info.Uses, f.Info.Uses)
		maps.Copy(info.Implicits, f.Info.Implicits)
		maps.Copy(info.Selections, f.Info.Selections)
		maps.Copy(info.Scopes, f.Info.Scopes)
		maps.Copy(info.Instances, f.Info.Instances)
		for _, v := range f.Info.FileVersions {
			info.FileVersions[&file] = v
		}
		for _, obj := range f.Info.Uses {
			if to, ok := obj.(*types.Func); ok && to.Pkg() == pkg && declaredWithoutContext(to.Origin()) {
				in[fn] = append(in[fn], to.Origin())
			}
		}
		slices.SortFunc(in[fn], byPos)
		in[fn] = slices.Compact(in[fn])
		queue = append(queue, in[fn]...)
	}
	if len(files) == 0 {
		return
	}
	slices.SortFunc(files, func(a, b *ast.File) int { return int(a.Package - b.Package) })
	calls := calledIn(info)
	below := map[*types.Package]analysis.Fact{}
	var found analysis.Fact
	t := a.FactTypes[0]
	own := reflect.MakeMap(reflect.TypeOf(t).Elem())
	add := func(one analysis.Fact) {
		if one != nil {
			for k, v := range reflect.ValueOf(one).Elem().Seq2() {
				own.SetMapIndex(k, v)
			}
		}
	}
	for _, fn := range calls[pkg] {
		add(c.done[fn])
	}
	pass := &analysis.Pass{
		Analyzer: a, Fset: d.o.Fset, Files: files, Pkg: pkg, TypesInfo: info, TypesSizes: d.o.Sizes, ReadFile: d.o.ReadFile,
		Report:            func(analysis.Diagnostic) {},
		ExportPackageFact: func(f analysis.Fact) { found = f },
		ExportObjectFact:  func(types.Object, analysis.Fact) {},
	}
	pass.ImportPackageFact = func(p *types.Package, fact analysis.Fact) bool {
		if p == pkg {
			// The functions that were done before.
			reflect.ValueOf(fact).Elem().Set(own)
			return own.Len() > 0
		}
		f, ok := below[p]
		if !ok {
			if to := d.owner(p); to == nil {
			} else if d.eligible(a, to) {
				f = d.callFact(a, to, calls[p], fact)
			} else {
				f = to.readFacts(on, a).pkg[reflect.TypeOf(fact)]
			}
			below[p] = f
		}
		if f == nil {
			return false
		}
		reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(f).Elem())
		return true
	}
	cfgs, err := d.controlFlow(on, pass)
	if err != nil {
		return
	}
	form, err := caughtBuild(func() *buildssa.SSA { return partssa.Build(d.partOf(on, pass, cfgs)) })
	if err != nil {
		return
	}
	forms := map[*types.Func][]*ssa.Function{}
	for _, f := range form.SrcFuncs {
		top := f
		for top.Parent() != nil {
			top = top.Parent()
		}
		if fn, ok := top.Object().(*types.Func); ok {
			forms[fn] = append(forms[fn], f)
		}
	}
	// Which function of a cycle comes first can decide what the entries of the others are.
	// Each cycle runs by itself, so that they do not depend on what was asked.
	for _, group := range cycles(in, fns) {
		part := &buildssa.SSA{Pkg: form.Pkg}
		for _, fn := range group {
			part.SrcFuncs = append(part.SrcFuncs, forms[fn]...)
		}
		pass.ResultOf = map[*analysis.Analyzer]any{buildssa.Analyzer: part}
		found = nil
		if _, err := runAnalyzer(a, pass); err != nil || found == nil {
			continue
		}
		entries := reflect.ValueOf(found).Elem()
		for _, fn := range group {
			if isGeneric(fn) || len(forms[fn]) == 0 {
				continue
			}
			k := reflect.ValueOf(forms[fn][0].RelString(nil))
			if v := entries.MapIndex(k); v.IsValid() {
				one := reflect.New(entries.Type())
				one.Elem().Set(reflect.MakeMap(entries.Type()))
				one.Elem().SetMapIndex(k, v)
				c.done[fn] = one.Interface().(analysis.Fact)
				add(c.done[fn])
			}
		}
	}
}

func byPos(a, b *types.Func) int { return cmp.Compare(a.Pos(), b.Pos()) }

// cycles groups the functions that refer to each other, each group in source order and
// after those that it refers to, as Tarjan's algorithm finds them.
func cycles(refs map[*types.Func][]*types.Func, from []*types.Func) (out [][]*types.Func) {
	index, low, done := map[*types.Func]int{}, map[*types.Func]int{}, map[*types.Func]bool{}
	var stack []*types.Func
	var visit func(fn *types.Func)
	visit = func(fn *types.Func) {
		index[fn] = len(index) + 1
		low[fn] = index[fn]
		stack = append(stack, fn)
		for _, to := range refs[fn] {
			if _, ok := refs[to]; !ok || done[to] {
				continue
			}
			if index[to] == 0 {
				visit(to)
				low[fn] = min(low[fn], low[to])
			} else {
				low[fn] = min(low[fn], index[to])
			}
		}
		if low[fn] == index[fn] {
			i := slices.Index(stack, fn)
			group := slices.Clone(stack[i:])
			stack = stack[:i]
			for _, f := range group {
				done[f] = true
			}
			slices.SortFunc(group, byPos)
			out = append(out, group)
		}
	}
	for _, fn := range from {
		if _, ok := refs[fn]; ok && index[fn] == 0 {
			visit(fn)
		}
	}
	return out
}

func caughtBuild(build func() *buildssa.SSA) (form *buildssa.SSA, err error) {
	_, err = runAnalyzer(&analysis.Analyzer{Name: "buildssa", Run: func(*analysis.Pass) (any, error) { form = build(); return nil, nil }}, nil)
	return form, err
}

// controlFlow runs ctrlflow on the files of pass.
func (d *onDemand) controlFlow(on *node, pass *analysis.Pass) (*ctrlflow.CFGs, error) {
	sub := *pass
	sub.Analyzer = ctrlflow.Analyzer
	sub.ResultOf = map[*analysis.Analyzer]any{inspect.Analyzer: inspector.New(pass.Files)}
	own := map[types.Object]bool{}
	sub.ExportObjectFact = func(obj types.Object, _ analysis.Fact) { own[obj] = true }
	sub.ImportObjectFact = func(obj types.Object, fact analysis.Fact) bool {
		if obj == nil || obj.Pkg() == nil {
			return false
		}
		if own[obj] {
			return true
		}
		to := d.owner(obj.Pkg())
		if to == nil {
			return false
		}
		if d.eligible(ctrlflow.Analyzer, to) || to.unit.Pkg.Standard && !to.hasShipped {
			_, ok := d.fact(ctrlflow.Analyzer, to, obj, fact)
			return ok
		}
		_, ok := to.readFacts(on, ctrlflow.Analyzer).obj[objKey{obj, reflect.TypeOf(fact)}]
		return ok
	}
	res, err := runAnalyzer(ctrlflow.Analyzer, &sub)
	if err != nil {
		return nil, err
	}
	return res.(*ctrlflow.CFGs), nil
}

// partOf says what go/ssa needs for the files of pass.
func (d *onDemand) partOf(on *node, pass *analysis.Pass, cfgs *ctrlflow.CFGs) partssa.Source {
	s := partssa.Source{
		Fset: pass.Fset, Pkg: pass.Pkg, Files: pass.Files, Info: pass.TypesInfo,
		NoReturn: cfgs.NoReturn, Part: true, Used: importuse.Referenced(pass), Undeclared: importuse.Missing(pass),
	}
	// contextcheck looks for these types among the imports.
	named := map[string][]string{"context": {"Context"}, "net/http": {"Request", "ResponseWriter"}}
	paths := map[string]bool{}
	for _, dep := range on.unit.Pkg.Imports {
		paths[dep.PkgPath] = true
		names := named[dep.PkgPath]
		if names == nil {
			continue
		}
		if p := d.types(dep); p != nil {
			for _, name := range names {
				if obj := p.Scope().Lookup(name); obj != nil && !slices.Contains(s.Used[p], obj) {
					s.Used[p] = append(s.Used[p], obj)
				}
			}
		}
	}
	for p := range s.Used {
		if paths[p.Path()] {
			s.Imports = append(s.Imports, p)
		}
	}
	return s
}

// documented returns fd with the comment above it, which can be one for the analyzer.
func (d *onDemand) documented(on *node, fd *ast.FuncDecl) *ast.FuncDecl {
	in, err := d.file(on, d.o.Fset.File(fd.Pos()))
	if err != nil {
		return fd
	}
	with := *fd
	with.Doc = in.src.Doc(fd)
	return &with
}

// readByCalls lists the packages of the standard library that have such entries. Bodies
// of other modules can call their functions where nothing that is checked refers to them.
func (e *execution) readByCalls() (out []*load.Package) {
	for _, p := range e.order {
		if n := e.nodes[p]; p.Standard && slices.ContainsFunc(n.run, hasEntries) {
			out = append(out, p)
		}
	}
	return out
}

// testsAddCalls reports whether a function of n may have another entry with the tests of
// src: go/ssa has only the packages that a package imports itself, and the methods of
// others have no entry there.
func testsAddCalls(fset *token.FileSet, n, src *node) bool {
	has := map[string]bool{}
	for _, d := range n.unit.Pkg.Imports {
		has[d.PkgPath] = true
	}
	added := map[string]bool{}
	for _, d := range src.unit.Pkg.Imports {
		if !has[d.PkgPath] {
			added[d.PkgPath] = true
		}
	}
	if added["net/http"] {
		return true // its types make a function a handler
	}
	for id, obj := range src.unit.Info.Uses {
		if fn, ok := obj.(*types.Func); ok && fn.Pkg() != nil && added[fn.Pkg().Path()] && fn.Signature().Recv() != nil && !isTestFile(fset.File(id.Pos()).Name()) {
			return true
		}
	}
	return false
}

// entryDigests lists what other packages can read in the entries of analyzers, by the
// package-level object that they refer to for it: the entry of an exported function, and
// those of the exported methods of a type.
func (n *node) entryDigests(analyzers []*analysis.Analyzer) ([]ObjectFacts, error) {
	var maps []reflect.Value
	for _, a := range analyzers {
		for _, f := range n.facts[a].own.pkg {
			maps = append(maps, reflect.ValueOf(f).Elem())
		}
	}
	var content []byte
	add := func(fn *types.Func) error {
		if !fn.Exported() || isGeneric(fn) {
			return nil
		}
		// FullName is the name in go/ssa of a function that is not generic.
		k := fn.FullName()
		for i, m := range maps {
			if v := m.MapIndex(reflect.ValueOf(k)); v.IsValid() {
				content = binary.AppendUvarint(appendString(content, k), uint64(i))
				var err error
				if content, err = appendValue(content, v); err != nil {
					return err
				}
			}
		}
		return nil
	}
	var out []ObjectFacts
	scope := n.unit.Types.Scope()
	for _, name := range scope.Names() {
		content = content[:0]
		switch obj := scope.Lookup(name).(type) {
		case *types.Func:
			if err := add(obj); err != nil {
				return nil, err
			}
		case *types.TypeName:
			// Another package can have a value of an unexported type.
			if t, ok := obj.Type().(*types.Named); ok && t.Obj() == obj {
				for _, m := range slices.SortedFunc(t.Methods(), func(a, b *types.Func) int { return strings.Compare(a.Name(), b.Name()) }) {
					if err := add(m); err != nil {
						return nil, err
					}
				}
			}
		}
		if len(content) > 0 {
			out = append(out, ObjectFacts{name, sha256.Sum256(content)})
		}
	}
	return out, nil
}
