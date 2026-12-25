package driver

import (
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
// another module goes without them, and one in the main module gets them from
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
	alone func() *node
	act   func(*node, *analysis.Analyzer)
	own   *node
	acted map[*analysis.Analyzer]bool
}

// takeFrom makes source the one that n has the facts of plan from.
func (n *node) takeFrom(source *node, plan *bodyPlan, fset *token.FileSet, syntax func() *bodySyntax) {
	n.source = source
	n.bodies = &bodyFacts{taken: map[*analysis.Analyzer]bool{}, acted: map[*analysis.Analyzer]bool{}, syntax: syntax, fset: fset}
	for _, a := range plan.facts {
		if n.facts[a] == nil {
			n.facts[a] = newExports()
			n.bodies.facts = append(n.bodies.facts, a)
		}
	}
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
	if src.root && (src.unit.Untyped() || changedByTests(b.fset, src, a)) {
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
		b.own = b.alone()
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
	if factType(a) != printfFact || !slices.ContainsFunc(n.unit.Pkg.GoFiles, isTestFile) {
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
	p := *n.unit.Pkg
	p.ID += " [bodies]"
	m := newNode(&p, check.ModeFull, plan.run)
	m.unit.Trimmed = true
	m.of = n
	return m
}

// parseBodies parses the package and leaves the bodies that facts can come from.
func (n *node) parseBodies(g *load.Graph, o check.Options) {
	o.Preparse = nil
	check.Parse(o, n.unit)
	n.syntax = newBodySyntax(g, n.unit.Pkg, n.unit.Files)
	n.factless = !n.syntax.trim()
	if n.prunable && len(n.unit.ParseErrors) == 0 {
		n.kept, n.pruned = keptImports(g, n.unit), true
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

// reusable finds the roots that have the facts of a dependency.
type reusable struct {
	byPath map[string]*load.Package
	nodes  map[*load.Package]*node
	// marking are the packages whose dependencies are being planned.
	marking map[*load.Package]bool
}

func newReusable(roots []*load.Package, nodes map[*load.Package]*node) *reusable {
	r := &reusable{byPath: map[string]*load.Package{}, nodes: nodes, marking: map[*load.Package]bool{}}
	for _, p := range roots {
		if p.ForTest == "" || p.ForTest == p.PkgPath && r.byPath[p.PkgPath] == nil {
			r.byPath[p.PkgPath] = p
		}
	}
	return r
}

// find returns the root that is the package p, or nil. One that depends on a
// package whose planning waits for p's is left out: the tests of two packages
// may import each other, and each would wait for the other's facts.
func (r *reusable) find(p *load.Package) *load.Package {
	v := r.byPath[p.PkgPath]
	if v == nil {
		return nil
	}
	seen := map[*load.Package]bool{}
	var waits func(q *load.Package) bool
	waits = func(q *load.Package) bool {
		if r.marking[q] {
			return true
		}
		if seen[q] || r.nodes[q] != nil || !inMainModule(q) {
			return false
		}
		seen[q] = true
		return slices.ContainsFunc(q.Imports, waits)
	}
	if waits(v) {
		return nil
	}
	return v
}

func (r *reusable) while(p *load.Package, plan func()) {
	was := r.marking[p]
	r.marking[p] = true
	plan()
	if !was {
		delete(r.marking, p)
	}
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
