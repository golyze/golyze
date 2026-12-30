package driver

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/objectpath"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// bodyPlan are the analyzers whose facts come from a source node.
//
// The facts of depSkip analyzers come from function bodies. A dependency in
// another module has them when an analyzer asks (ondemand.go), and one in the main module gets them from
// its source:
//
//   - A root that is the same package: with its tests, or as go recompiles it
//     for the test of another package. Its analyzers run anyway.
//   - Otherwise a unit of its own for the bodies, which nothing imports, so that
//     importers wait for the declarations only. It keeps the bodies that a fact
//     can come from.
//
// Its importers read the facts through take, which finds the objects of the
// dependency that they are about.
type bodyPlan struct {
	facts []*analysis.Analyzer
	run   []*analysis.Analyzer // facts, with all they take
}

func planBodies(x *exactCopies, withFacts []*analysis.Analyzer) *bodyPlan {
	b := &bodyPlan{}
	for _, a := range withFacts {
		if len(a.FactTypes) > 0 && x.tier(a) == depSkip {
			b.facts = append(b.facts, a)
		}
	}
	b.run = x.closure(b.facts)
	return b
}

// bodyFacts is what a node with a source keeps to read its facts.
type bodyFacts struct {
	facts []*analysis.Analyzer // those the source has and the node does not run
	mu    sync.Mutex
	taken map[*analysis.Analyzer]bool
	enc   objectpath.Encoder
	fset  *token.FileSet
	// syntax reads the declarations of a source that is a root, without its tests.
	syntax func() *bodySyntax
	// alone makes and checks a unit for the bodies after all, and act runs an
	// analyzer on it, for facts that the source, a root, does not have right.
	// printf: those are printf's only.
	alone func(printf bool) *node
	act   func(*node, *analysis.Analyzer)
	own   *node
	// untyped: the source does not compile, so none of its facts are used.
	untyped bool
	acted   map[*analysis.Analyzer]bool
}

// takeFrom makes source the one that n has the facts of plan from.
func (n *node) takeFrom(source *node, plan *bodyPlan, fset *token.FileSet, syntax func() *bodySyntax) {
	n.source = source
	source.readers.Add(1)
	n.bodies = &bodyFacts{taken: map[*analysis.Analyzer]bool{}, acted: map[*analysis.Analyzer]bool{}, syntax: syntax, fset: fset}
	for _, a := range plan.facts {
		if n.facts[a] == nil {
			n.facts[a] = newExports()
			n.bodies.facts = append(n.bodies.facts, a)
		}
	}
}

// drop forgets what facts are taken from, once all are.
func (b *bodyFacts) drop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.syntax, b.own = nil, nil
}

// takes lists the analyzers whose facts about n come from its source.
func (n *node) takes() []*analysis.Analyzer {
	if n.bodies == nil {
		return nil
	}
	return n.bodies.facts
}

// take fills the facts of a about n from its source, whose run of a is over. It
// leaves out those that nothing reads, of which a root has all and a unit for
// bodies only some. Otherwise the two would mostly give other digests, and a run
// of the whole module after one of a package would compute importers again.
func (n *node) take(a *analysis.Analyzer) {
	b := n.bodies
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.taken[a] || !slices.Contains(b.facts, a) || n.unit.Types == nil {
		return
	}
	b.taken[a] = true
	if n.unit.Mode == check.ModeFull && n.unit.Untyped() {
		return // as when the analyzers run on n itself
	}
	src := n.source
	if lacksImport(a, n.unit.Pkg) {
		return // its tests can have the import
	}
	if b.untyped = src.root && src.unit.Untyped(); b.untyped || src.root && changedByTests(b.fset, src, a) || src.root && hasEntries(a) && testsAddCalls(b.fset, n, src) {
		src = b.runAlone(a)
	}
	e := src.facts[a]
	if e == nil {
		return
	}
	nilness, open := factType(a) == nilnessFact, src.open
	if nilness && src.root {
		open = b.syntax().mayNotBeNilAmong(src.unit.Info)
	}
	to := n.facts[a].own
	for k, f := range e.own.obj {
		if nilness && !open[k.obj] {
			continue
		}
		path, err := b.enc.For(k.obj)
		if err != nil || !nameable(k.obj, path) {
			continue
		}
		if obj, err := objectpath.Object(n.unit.Types, path); err == nil {
			to.obj[objKey{obj, k.t}] = f
		}
	}
	maps.Copy(to.pkg, e.own.pkg)
}

// nameable reports whether importers can name obj, or the function that it is a
// parameter of.
func nameable(obj types.Object, path objectpath.Path) bool {
	if i := strings.LastIndex(string(path), ".PA"); i >= 0 {
		fn, err := objectpath.Object(obj.Pkg(), path[:i])
		return err == nil && fn.Exported()
	}
	return obj.Exported()
}

// runAlone runs a and what it takes on a unit for the bodies of the package.
func (b *bodyFacts) runAlone(a *analysis.Analyzer) *node {
	if b.own == nil {
		b.own = b.alone(!b.untyped && !slices.ContainsFunc(b.facts, hasEntries))
	}
	var act func(a *analysis.Analyzer)
	act = func(a *analysis.Analyzer) {
		if b.acted[a] {
			return
		}
		b.acted[a] = true
		for _, r := range a.Requires {
			act(b.own.requirement(a, r))
		}
		b.act(b.own, a)
	}
	act(a)
	return b.own
}

const (
	printfFact  = "github.com/golyze/golyze/internal/third_party/xtools/printf.isWrapper"
	nilnessFact = "honnef.co/go/tools/analysis/facts/nilness.nilnessFact"
)

// changedByTests reports whether the test files of a root may be why a fact of
// a holds, which importers do not see. Only printf's facts can be: a method of
// an interface is a wrapper when what is assigned to the interface is, and a
// variable or field when a function assigned to it is.
func changedByTests(fset *token.FileSet, n *node, a *analysis.Analyzer) bool {
	if factType(a) != printfFact || !slices.ContainsFunc(n.unit.Pkg.Sources, isTestFile) {
		return false
	}
	inTest := func(pos token.Pos) bool { return isTestFile(fset.File(pos).Name()) }
	vars := map[types.Object]bool{}
	for k := range n.facts[a].own.obj {
		if inTest(k.obj.Pos()) {
			continue
		}
		// One that importers cannot name counts too: an exported function that
		// calls it is a wrapper then.
		if v, ok := k.obj.(*types.Var); ok {
			if v.IsField() || v.Parent() == v.Pkg().Scope() {
				vars[v] = true
			}
		} else if fn, ok := k.obj.(*types.Func); !ok {
			return true
		} else if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
			return true
		}
	}
	return len(vars) > 0 && slices.ContainsFunc(n.unit.Files, func(f *ast.File) bool {
		return inTest(f.FileStart) && assignsAny(f, n.unit.Info, vars)
	})
}

func assignsAny(f *ast.File, info *types.Info, vars map[types.Object]bool) (yes bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, e := range as.Lhs {
				e = ast.Unparen(e)
				if sel, ok := e.(*ast.SelectorExpr); ok {
					e = sel.Sel
				}
				if id, ok := e.(*ast.Ident); ok {
					v, ok := info.ObjectOf(id).(*types.Var)
					yes = yes || ok && vars[v.Origin()]
				}
			}
		}
		return !yes
	})
	return yes
}

func isTestFile(name string) bool { return strings.HasSuffix(name, "_test.go") }

// newBodiesNode makes the node for the bodies of n's package.
func newBodiesNode(n *node, plan *bodyPlan, newNode func(*load.Package, check.Mode, []*analysis.Analyzer) *node) *node {
	p := n.unit.Pkg.Copy()
	p.ID += " [bodies]"
	m := newNode(p, check.ModeFull, plan.run)
	m.unit.Trimmed = true
	m.of = n
	return m
}

// parseBodies parses the package and leaves the bodies that facts can come
// from, or with printf only printf's.
func (n *node) parseBodies(g *load.Graph, o check.Options, printf bool) {
	o.Preparse = nil
	check.Parse(o, n.unit)
	n.syntax = newBodySyntax(n.unit.Pkg, n.unit.Files)
	// Every body can lead to an entry of a function.
	if printf || !slices.ContainsFunc(n.run, func(a *analysis.Analyzer) bool { return hasEntries(a) && !lacksImport(a, n.unit.Pkg) }) {
		n.factless = !n.syntax.trim(printf)
	}
	if n.prunable && len(n.unit.ParseErrors) == 0 {
		n.kept, n.pruned = keptImports(n.unit), true
	}
}

// references are the objects that n's declarations refer to and those that the
// bodies do which its facts come from, so that a cache entry of the package
// holds for as long as both. A test file of the source can refer to packages
// that n does not depend on.
func (n *node) references(nodes map[*load.Package]*node) (objs []types.Object, dots []string) {
	objs, dots = n.unit.Refers, n.unit.DotImports
	if n.source == nil {
		return objs, dots
	}
	units := []*check.Unit{n.source.unit}
	if own := n.bodies.own; own != nil {
		units = append(units, own.unit)
	}
	seen := map[types.Object]bool{}
	for _, o := range objs {
		seen[o] = true
	}
	objs, dots = slices.Clip(objs), slices.Clip(dots)
	var here map[string]*node
	if n.recompiled() {
		here = nodesByPath(n.unit.Pkg, nodes)
	}
	for _, u := range units {
		for _, o := range u.Refers {
			if here != nil {
				if d := here[o.Pkg().Path()]; d != nil && d.unit.Types != nil {
					o = d.unit.Types.Scope().Lookup(o.Name())
				}
			}
			if o == nil || !seen[o] {
				seen[o] = true
				objs = append(objs, o)
			}
		}
		for _, d := range u.DotImports {
			if !slices.Contains(dots, d) {
				dots = append(dots, d)
			}
		}
	}
	return objs, dots
}

// recompiled reports whether n is the copy of a package that go compiles again
// for the test of another one. It imports such copies too, unlike its source.
func (n *node) recompiled() bool { return n.source.root && n.unit.Pkg.ForTest != "" }

func nodesByPath(p *load.Package, nodes map[*load.Package]*node) map[string]*node {
	out := map[string]*node{}
	var walk func(p *load.Package)
	walk = func(p *load.Package) {
		for _, d := range p.Imports {
			if dn := nodes[d]; dn != nil && out[d.PkgPath] == nil {
				out[d.PkgPath] = dn
				walk(d)
			}
		}
	}
	walk(p)
	return out
}

// checkedAgainst lists what n was checked against, its bodies too; pruned is
// false when that is all it imports.
func (n *node) checkedAgainst() (kept []*load.Package, pruned bool) {
	if n.source == nil || !n.pruned {
		return n.kept, n.pruned
	}
	if !n.source.pruned {
		return nil, false
	}
	kept = slices.Clip(n.kept)
	for _, d := range n.source.kept {
		if !slices.Contains(kept, d) {
			kept = append(kept, d)
		}
	}
	return kept, true
}

// reusable has the roots that dependencies in the main module get their facts
// from, by package path.
type reusable map[string]*load.Package

// newReusable picks them. The tests of two packages may import each other, and
// each would wait for the other's facts, so a root that waits for its own is
// left out. The largest go first: what is left out is checked again.
func newReusable(roots, others []*load.Package, sources *load.Sources) reusable {
	all := reusable{}
	for _, p := range roots {
		if p.ForTest == "" || p.ForTest == p.PkgPath && all[p.PkgPath] == nil {
			all[p.PkgPath] = p
		}
	}
	picked, looped := reusable{}, []*load.Package{}
	in := loops(append(slices.Clone(roots), others...), all)
	for path, v := range all {
		if in[v] {
			looped = append(looped, v)
		} else {
			picked[path] = v
		}
	}
	size := map[*load.Package]int{}
	for _, v := range looped {
		size[v] = sourceSize(v, sources)
	}
	slices.SortFunc(looped, func(a, b *load.Package) int {
		return cmp.Or(cmp.Compare(size[b], size[a]), cmp.Compare(a.ID, b.ID))
	})
	for _, v := range looped {
		picked[v.PkgPath] = v
		if picked.waits(v, in) {
			delete(picked, v.PkgPath)
		}
	}
	return picked
}

// of returns the root that p gets its facts from, or nil.
func (r reusable) of(p *load.Package) *load.Package {
	if v := r[p.PkgPath]; v != p {
		return v
	}
	return nil
}

// after calls f for what p waits for: its imports, and the root it gets its
// facts from. A package of another module can import one of the main module.
func (r reusable) after(p *load.Package, f func(*load.Package)) {
	for _, d := range p.Imports {
		if !d.Standard {
			f(d)
		}
	}
	if v := r.of(p); v != nil {
		f(v)
	}
}

// waits reports whether v waits for itself. All that it waits for on the way is
// in the same loops.
func (r reusable) waits(v *load.Package, in map[*load.Package]bool) (yes bool) {
	seen := map[*load.Package]bool{}
	var visit func(q *load.Package)
	visit = func(q *load.Package) {
		r.after(q, func(d *load.Package) {
			yes = yes || d == v
			if !yes && in[d] && !seen[d] {
				seen[d] = true
				visit(d)
			}
		})
	}
	visit(v)
	return yes
}

// loops has the packages that wait for themselves with r, as Tarjan's algorithm
// finds them.
func loops(from []*load.Package, r reusable) map[*load.Package]bool {
	in := map[*load.Package]bool{}
	index, low := map[*load.Package]int{}, map[*load.Package]int{}
	done := map[*load.Package]bool{}
	var stack []*load.Package
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		index[p] = len(index) + 1
		low[p] = index[p]
		stack = append(stack, p)
		r.after(p, func(d *load.Package) {
			if index[d] == 0 {
				visit(d)
				low[p] = min(low[p], low[d])
			} else if !done[d] {
				low[p] = min(low[p], index[d])
			}
		})
		if low[p] < index[p] {
			return
		}
		i := slices.Index(stack, p)
		for _, q := range stack[i:] {
			done[q] = true
			in[q] = len(stack)-i > 1
		}
		stack = stack[:i]
	}
	for _, p := range from {
		if index[p] == 0 {
			visit(p)
		}
	}
	return in
}

// source returns the runs that the facts of a about n come from, or nil. When
// they are computed again without the source (take), that reads the facts of
// what n itself imports. A source has the same imports unless n is recompiled.
func (r *factRuns) source(n *node, a *analysis.Analyzer) []*task {
	if n.source == nil || !slices.Contains(n.bodies.facts, a) {
		return nil
	}
	k := factKey{n.unit.Pkg, a}
	if ts := r.below[k]; ts != nil {
		return ts
	}
	out := []*task{n.source.actions[a]}
	if n.recompiled() {
		seen := map[*analysis.Analyzer]bool{}
		var add func(a *analysis.Analyzer)
		add = func(a *analysis.Analyzer) {
			if seen[a] {
				return
			}
			seen[a] = true
			if len(a.FactTypes) > 0 {
				for _, t := range r.prereqs(n.unit.Pkg, a) {
					if !slices.Contains(out, t) {
						out = append(out, t)
					}
				}
			}
			for _, q := range a.Requires {
				add(n.source.requirement(a, q))
			}
		}
		add(a)
	}
	r.below[k] = out
	return out
}
