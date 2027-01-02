package driver

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"slices"
	"sync"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// onDemand computes the facts of depSkip analyzers about dependencies in other modules,
// for the functions that an analyzer asks about.
type onDemand struct {
	o     Options
	copts check.Options
	exact *exactCopies
	// owner finds the node of a package.
	owner func(*types.Package) *node
	// node finds the node of a package that was checked.
	node func(*load.Package) *node
	// types returns the types of a package, which it checks when the run went without.
	types func(*load.Package) *types.Package
	// wholePackage runs a on the bodies of a package that printf's facts can be from.
	wholePackage func(a *analysis.Analyzer, on *node) map[place]analysis.Fact
	// checkAgain returns a node of on's package whose types are from its source.
	checkAgain func(on *node) *node
}

const (
	evenFact     = "honnef.co/go/tools/staticcheck/sa5012.evenElements"
	pureFact     = "honnef.co/go/tools/analysis/facts/purity.IsPure"
	noReturnFact = "golang.org/x/tools/go/analysis/passes/ctrlflow.noReturn"
)

// asked is what is known on demand about one package.
type asked struct {
	mu    sync.Mutex
	files map[*token.File]func() (*sourceFile, error)
	decls map[*types.Func]func() (*declared, error)
	funcs map[*types.Func]func() (*check.Function, error)
	// named has the functions and methods by name, never whether one of them may never
	// return, and methods the names of each type's methods.
	named   map[string][]*types.Func
	never   map[neverKey]bool
	methods map[string]map[string]bool
	done    map[askKey]*answer
	// whole has printf's facts from all of the package, and params the functions by
	// their parameters.
	whole  func() map[place]analysis.Fact
	params map[*types.Var]*types.Func

	callsOnce sync.Once
	calls     *callFacts

	keptOnce sync.Once
	answers  *answers
}

// place is where an object is declared, which is the same in each check of a package. An
// object path is not enough: a variable that is not exported has none, and an exported
// function that calls it is a wrapper when it is. The file has no directory, because the
// bundled types of the standard library name that of the machine that made them.
type place struct {
	file   string
	offset int
}

func placeOf(fset *token.FileSet, obj types.Object) (place, bool) {
	f := fset.File(obj.Pos())
	if f == nil {
		return place{}, false
	}
	return place{filepath.Base(f.Name()), f.Offset(obj.Pos())}, true
}

// sourceFile is a file, with what its imports say about the functions in it.
type sourceFile struct {
	src *check.Source
	// syntax[0] reads the function that is asked about, and each other the ones that the
	// functions before it call. Those that call each other end at the last, whichever of
	// them is asked about first.
	syntax [4]bodySyntax
}

// declared is the declaration of a function, not type-checked.
type declared struct {
	*function
	in *sourceFile
}

type neverKey struct {
	name  string
	depth int
}

type askKey struct {
	a  *analysis.Analyzer
	fn *types.Func
	// rough is of nilness: the functions that fn calls are not asked about when
	// mayNotBeNil tells enough.
	rough bool
}

// answer is a finished run of an analyzer on a function.
type answer struct {
	result any
	facts  map[objKey]analysis.Fact
	err    error
}

// asking is one question from an analyzer of the run, with the runs that it leads to.
// Their order is that of Tarjan's algorithm: functions that need facts of each other get
// none, as which of them is asked first would decide what the facts are.
type asking struct {
	d     *onDemand
	index map[askKey]int
	low   map[askKey]int
	stack []askKey
	got   map[askKey]*answer // of the stack
}

// eligible reports whether the facts of a about on come from questions. Of the main module they
// do for a package that the run skipped, as only bodies of other modules refer to it.
func (d *onDemand) eligible(a *analysis.Analyzer, on *node) bool {
	p := on.unit.Pkg
	return d != nil && !p.Standard && !on.root && on.source == nil && len(a.FactTypes) > 0 &&
		d.exact.origOf[a] == nil && depTiers[factType(a)] == depSkip && (!inMainModule(p) || on.facts[a] == nil) && !slices.Contains(on.run, a)
}

// fact answers a question of an analyzer about obj, which on declares. want is the fact
// that the analyzer reads the answer into.
func (d *onDemand) fact(a *analysis.Analyzer, on *node, obj types.Object, want analysis.Fact) (analysis.Fact, bool) {
	return d.answered(a, on, obj, want, func() (analysis.Fact, bool) {
		q := &asking{d: d, index: map[askKey]int{}, low: map[askKey]int{}, got: map[askKey]*answer{}}
		return q.fact(nil, a, on, obj, want)
	})
}

// ask is fact for an analyzer that runs on n.
func (n *node) ask(a *analysis.Analyzer, on *node, obj types.Object, want analysis.Fact) (analysis.Fact, bool) {
	n.mu.Lock()
	if n.asks == nil {
		n.asks = map[*load.Package]bool{}
	}
	n.asks[on.unit.Pkg] = true
	n.mu.Unlock()
	return n.onDemand.fact(a, on, obj, want)
}

// asksOfAll lists the packages that the facts and findings of n come from functions of:
// those that its analyzers asked about, and those of the units that it has facts from.
func (n *node) asksOfAll() (out []*load.Package) {
	from := []*node{n}
	if n.source != nil {
		from = append(from, n.source)
		if n.bodies.own != nil {
			from = append(from, n.bodies.own)
		}
	}
	for _, m := range from {
		m.mu.Lock()
		for p := range m.asks {
			if !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		m.mu.Unlock()
	}
	return out
}

func (q *asking) fact(from *askKey, a *analysis.Analyzer, on *node, obj types.Object, want analysis.Fact) (analysis.Fact, bool) {
	if hasEntries(a) {
		return nil, false // it is about the package
	}
	if factType(a) == printfFact && onlyPackageTells(obj) {
		return q.d.packageFact(a, on, obj)
	}
	fn, ok := obj.(*types.Func)
	if v, isVar := obj.(*types.Var); isVar && factType(a) == evenFact {
		fn = on.functions().withParam(v)
		ok = fn != nil
	}
	if !ok {
		return nil, false
	}
	if on.stored {
		on = q.d.withBodies(on)
		same := q.d.sameFunc(on, fn)
		if same == nil {
			return nil, false
		}
		if v, isVar := obj.(*types.Var); isVar {
			i := slices.Index(slices.Collect(fn.Signature().Params().Variables()), v)
			obj = same.Signature().Params().At(i)
		} else {
			obj = same
		}
		fn = same
	}
	byName := false
	if on.unit.Pkg.Standard {
		if factType(a) == noReturnFact && fn.Signature().Recv() == nil && stdNeverReturns[fn.Pkg().Path()+"."+fn.Name()] {
			return reflect.New(reflect.TypeOf(want).Elem()).Interface().(analysis.Fact), true // some have no body
		}
		byName = factType(a) == pureFact
	}
	result, rough := -1, false
	if w, ok := want.(interface{ Wanted() (int, bool) }); ok {
		result, rough = w.Wanted()
		if from != nil {
			rough = from.rough
		}
	}
	if !byName && (!mayHaveFact(a, fn) || !q.d.mayHave(a, on, fn, result, rough)) {
		return nil, false
	}
	ans := q.run(from, askKey{a, fn, rough}, on)
	if ans == nil {
		return nil, false
	}
	f, ok := ans.facts[objKey{obj, reflect.TypeOf(want)}]
	return f, ok
}

// run returns the answer for k, or nil when it is not to be used: k is in a cycle.
func (q *asking) run(from *askKey, k askKey, on *node) *answer {
	st := on.askedOf()
	st.mu.Lock()
	ans := st.done[k]
	st.mu.Unlock()
	if ans != nil {
		return ans
	}
	if i, ok := q.index[k]; ok {
		if from != nil {
			q.low[*from] = min(q.low[*from], i)
		}
		return nil
	}
	n := len(q.index)
	q.index[k], q.low[k] = n, n
	q.stack = append(q.stack, k)
	ans = q.compute(k, on)
	q.got[k] = ans
	if from != nil {
		q.low[*from] = min(q.low[*from], q.low[k])
	}
	if q.low[k] < n {
		return &answer{result: ans.result, err: ans.err}
	}
	i := slices.Index(q.stack, k)
	members := q.stack[i:]
	q.stack = q.stack[:i]
	for _, m := range members {
		got := q.got[m]
		if len(members) > 1 {
			got.facts = nil
		}
		ms := q.d.owner(m.fn.Pkg()).askedOf()
		ms.mu.Lock()
		if ms.done[m] == nil {
			ms.done[m] = got
		}
		ms.mu.Unlock()
		delete(q.got, m)
	}
	return ans
}

func (n *node) askedOf() *asked {
	n.askOnce.Do(func() {
		n.asked = &asked{files: map[*token.File]func() (*sourceFile, error){}, decls: map[*types.Func]func() (*declared, error){}, never: map[neverKey]bool{}, funcs: map[*types.Func]func() (*check.Function, error){}, done: map[askKey]*answer{}}
	})
	return n.asked
}

func (q *asking) compute(k askKey, on *node) *answer {
	d := q.d
	f, err := d.function(on, k.fn)
	if err != nil {
		return &answer{err: err}
	}
	ans := &answer{facts: map[objKey]analysis.Fact{}}
	resultOf := map[*analysis.Analyzer]any{}
	for _, r := range k.a.Requires {
		ra := q.run(&k, askKey{r, k.fn, false}, on)
		if ra == nil || ra.err != nil {
			return &answer{err: fmt.Errorf("%s did not run", r.Name)}
		}
		resultOf[r] = ra.result
	}
	u := on.unit
	pass := &analysis.Pass{
		Analyzer: k.a, Fset: d.o.Fset, Files: []*ast.File{f.File}, Pkg: u.Types, TypesInfo: f.Info, TypesSizes: d.o.Sizes,
		ResultOf: resultOf, ReadFile: d.o.ReadFile, Report: func(analysis.Diagnostic) {},
	}
	if m := u.Pkg.Module; m != nil {
		pass.Module = &analysis.Module{Path: m.Path, Version: m.Version, GoVersion: "go" + m.GoVersion}
	}
	pass.ExportObjectFact = func(obj types.Object, fact analysis.Fact) { ans.facts[objKey{obj, reflect.TypeOf(fact)}] = fact }
	pass.ImportObjectFact = func(obj types.Object, fact analysis.Fact) bool {
		if obj == nil || obj.Pkg() == nil {
			return false
		}
		t, a := reflect.TypeOf(fact), k.a
		if !slices.ContainsFunc(a.FactTypes, func(f analysis.Fact) bool { return reflect.TypeOf(f) == t }) {
			// buildir asks for the facts of ctrlflow, which it requires.
			for _, r := range a.Requires {
				if len(r.FactTypes) > 0 && reflect.TypeOf(r.FactTypes[0]) == t {
					a = r
				}
			}
		}
		got, ok := ans.facts[objKey{obj, t}]
		if !ok {
			if obj == k.fn {
				return false
			}
			to := d.owner(obj.Pkg())
			if to == nil {
				return false
			}
			// The facts of a standard library that golyze ships none of are there only for
			// what the run computes, which can be less with a cache.
			if to == on || d.eligible(a, to) || to.unit.Pkg.Standard && !to.hasShipped {
				got, ok = q.fact(&k, a, to, obj, fact)
			} else {
				got, ok = to.readFacts(on, a).obj[objKey{obj, t}]
			}
		}
		if ok {
			reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(got).Elem())
		}
		return ok
	}
	pass.ImportPackageFact = func(*types.Package, analysis.Fact) bool { return false }
	pass.ExportPackageFact = func(analysis.Fact) {}
	pass.AllObjectFacts = func() []analysis.ObjectFact { panic("not on a function alone") }
	pass.AllPackageFacts = func() []analysis.PackageFact { panic("not on a function alone") }
	ans.result, ans.err = runAnalyzer(k.a, pass)
	return ans
}

func (d *onDemand) function(on *node, fn *types.Func) (*check.Function, error) {
	st := on.askedOf()
	st.mu.Lock()
	get := st.funcs[fn]
	if get == nil {
		get = sync.OnceValues(func() (*check.Function, error) {
			return d.check(on, fn)
		})
		st.funcs[fn] = get
	}
	st.mu.Unlock()
	return get()
}

func (d *onDemand) check(on *node, fn *types.Func) (*check.Function, error) {
	fd, err := d.declared(on, fn)
	if err != nil {
		return nil, err
	}
	p := on.unit.Pkg
	return check.CheckFunction(d.o.Fset, p, fd.in.src, fn, fd.decl, func(path string) *types.Package {
		if dep := p.Import(path); dep != nil {
			return d.types(dep)
		}
		return nil
	})
}

func (d *onDemand) declared(on *node, fn *types.Func) (*declared, error) {
	st := on.askedOf()
	st.mu.Lock()
	get := st.decls[fn]
	if get == nil {
		get = sync.OnceValues(func() (*declared, error) {
			in, err := d.file(on, d.o.Fset.File(fn.Pos()))
			if err != nil {
				return nil, err
			}
			fd, err := in.src.Parse(fn)
			if err != nil {
				return nil, err
			}
			return &declared{&function{decl: fd, file: in.syntax[0].files[0]}, in}, nil
		})
		st.decls[fn] = get
	}
	st.mu.Unlock()
	return get()
}

func (d *onDemand) file(on *node, tf *token.File) (*sourceFile, error) {
	st := on.askedOf()
	st.mu.Lock()
	get := st.files[tf]
	if get == nil {
		get = sync.OnceValues(func() (*sourceFile, error) {
			text, err := d.copts.ReadFile(tf.Name())
			if err != nil {
				return nil, err
			}
			src, err := check.NewSource(tf, text)
			if err != nil {
				return nil, err
			}
			out := &sourceFile{src: src}
			syntax := newBodySyntax(on.unit.Pkg, []*ast.File{{Imports: src.Imports()}})
			syntax.methods = on.functions().methods
			for i := range out.syntax {
				out.syntax[i] = *syntax
				out.syntax[i].apart = func(dep *load.Package, name string) bool {
					to := on
					if dep != nil {
						to = d.node(dep)
					}
					return i == len(out.syntax)-1 || to == nil || d.neverReturns(to, neverKey{name, i + 1})
				}
			}
			return out, nil
		})
		st.files[tf] = get
	}
	st.mu.Unlock()
	return get()
}

// neverReturns reports whether a function or method of on's package that is called k.name
// may never return, as far as k.depth lets it look.
func (d *onDemand) neverReturns(on *node, k neverKey) bool {
	on = d.withBodies(on) // a function that never returns often calls an unexported one
	st := on.functions()
	st.mu.Lock()
	never, ok := st.never[k]
	st.mu.Unlock()
	if ok {
		return never
	}
	for _, fn := range st.named[k.name] {
		fd, err := d.declared(on, fn)
		never = never || err == nil && !fd.in.syntax[k.depth].returns(fd.function)
	}
	st.mu.Lock()
	st.never[k] = never
	st.mu.Unlock()
	return never
}

// mayHave reports whether the declaration of fn lets a have a fact about it.
func (d *onDemand) mayHave(a *analysis.Analyzer, on *node, fn *types.Func, result int, rough bool) bool {
	fd, err := d.declared(on, fn)
	if err != nil {
		return factType(a) == noReturnFact && neverByName[on.unit.Pkg.PkgPath]
	}
	s := &fd.in.syntax[0]
	switch factType(a) {
	case printfFact:
		return printsArguments(fd.decl)
	case nilnessFact:
		if !rough {
			return true
		}
		open := s.openResults(fd.function)
		return slices.Contains(open, true) && (result < 0 || result < len(open) && open[result])
	case noReturnFact:
		return !s.returns(fd.function)
	case evenFact:
		return s.checksEven(fd.function)
	case pureFact:
		return s.mayBePure(fd.decl)
	}
	return true
}

// onlyPackageTells reports whether obj may be a printf wrapper for a reason that can be
// anywhere in its package: a method of an interface is one when what is assigned to
// the interface is, and a variable or field when a function assigned to it is.
func onlyPackageTells(obj types.Object) bool {
	sig, ok := obj.Type().Underlying().(*types.Signature)
	if !ok || !printsAny(sig) {
		return false
	}
	switch obj := obj.(type) {
	case *types.Var:
		return obj.IsField() || obj.Parent() == obj.Pkg().Scope()
	case *types.Func:
		return sig.Recv() != nil && types.IsInterface(sig.Recv().Type())
	}
	return false
}

// packageFact answers from an analysis of all of the package that such a reason can be in.
func (d *onDemand) packageFact(a *analysis.Analyzer, on *node, obj types.Object) (analysis.Fact, bool) {
	st := on.askedOf()
	st.mu.Lock()
	if st.whole == nil {
		st.whole = sync.OnceValue(func() map[place]analysis.Fact {
			return d.wholePackage(a, on)
		})
	}
	st.mu.Unlock()
	at, ok := placeOf(d.o.Fset, obj)
	if !ok {
		return nil, false
	}
	f, ok := st.whole()[at]
	return f, ok
}

// functions fills in what the declarations of the package say.
func (n *node) functions() *asked {
	st := n.askedOf()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.named != nil {
		return st
	}
	st.named, st.methods = map[string][]*types.Func{}, map[string]map[string]bool{}
	add := func(fn *types.Func) {
		st.named[fn.Name()] = append(st.named[fn.Name()], fn)
	}
	scope := n.unit.Types.Scope()
	for _, name := range scope.Names() {
		switch obj := scope.Lookup(name).(type) {
		case *types.Func:
			add(obj)
		case *types.TypeName:
			if named, ok := obj.Type().(*types.Named); ok && !obj.IsAlias() {
				st.methods[name] = map[string]bool{}
				for m := range named.Methods() {
					st.methods[name][m.Name()] = true
					add(m)
				}
			}
		}
	}
	return st
}

// withParam finds the function that has the parameter v.
func (st *asked) withParam(v *types.Var) *types.Func {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.params == nil {
		st.params = map[*types.Var]*types.Func{}
		for _, fns := range st.named {
			for _, fn := range fns {
				for p := range fn.Signature().Params().Variables() {
					st.params[p] = fn
				}
			}
		}
	}
	return st.params[v]
}

func printsAny(sig *types.Signature) bool {
	if !sig.Variadic() {
		return false
	}
	s, ok := sig.Params().At(sig.Params().Len() - 1).Type().(*types.Slice)
	if !ok {
		return false
	}
	iface, ok := types.Unalias(s.Elem()).(*types.Interface)
	return ok && iface.Empty()
}

// mayHaveFact reports whether the signature of fn lets a have a fact about it.
func mayHaveFact(a *analysis.Analyzer, fn *types.Func) bool {
	sig := fn.Signature()
	if fn.Origin() != fn || sig.Recv() != nil && types.IsInterface(sig.Recv().Type()) {
		return false
	}
	switch factType(a) {
	case printfFact:
		return printsAny(sig)
	case nilnessFact:
		for v := range sig.Results().Variables() {
			switch v.Type().Underlying().(type) {
			case *types.Struct, *types.Array:
			case *types.Basic:
				if v.Type().Underlying() == types.Typ[types.UnsafePointer] {
					return true
				}
			default:
				return true
			}
		}
		return false
	case pureFact:
		if sig.Results().Len() == 0 || sig.Recv() != nil && !basicOnly(sig.Recv().Type()) {
			return false
		}
		for v := range sig.Params().Variables() {
			if !basicOnly(v.Type()) {
				return false
			}
		}
	}
	return true
}

func basicOnly(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return true
	case *types.Struct:
		for f := range u.Fields() {
			if !basicOnly(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}
