// Package driver runs go/analysis analyzers over checked packages.
//
// The unit of scheduling is a package: its analyzers run in dependency
// order on one goroutine, after the packages it imports, when any of them
// uses facts. Every package comes from one type-checking universe, so a
// types.Object is the same pointer in the package that declares it and in
// its importers, and facts are kept as plain values keyed by object.
package driver

import (
	"fmt"
	"go/token"
	"go/types"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/wadackel/golt/internal/check"
	"github.com/wadackel/golt/internal/load"
)

// Diagnostic is one analyzer report on a root package.
type Diagnostic struct {
	Pkg      *load.Package
	Analyzer *analysis.Analyzer
	analysis.Diagnostic
}

// Options control one run.
type Options struct {
	Fset      *token.FileSet
	Sizes     types.Sizes
	Procs     int
	Analyzers []*analysis.Analyzer // whose diagnostics are reported
	Timing    bool
}

// Result of a run.
type Result struct {
	Diagnostics []Diagnostic
	Errors      []error
	// Time spent per analyzer, summed over packages, when Options.Timing.
	Time map[*analysis.Analyzer]time.Duration
}

// NeedsFacts reports whether running analyzers requires running some
// analyzer on dependencies too.
func NeedsFacts(analyzers []*analysis.Analyzer) bool {
	for _, a := range closure(analyzers) {
		if len(a.FactTypes) > 0 {
			return true
		}
	}
	return false
}

// closure lists analyzers with everything they require, requirements first.
func closure(analyzers []*analysis.Analyzer) []*analysis.Analyzer {
	var out []*analysis.Analyzer
	seen := map[*analysis.Analyzer]bool{}
	var visit func(a *analysis.Analyzer)
	visit = func(a *analysis.Analyzer) {
		if seen[a] {
			return
		}
		seen[a] = true
		for _, r := range a.Requires {
			visit(r)
		}
		out = append(out, a)
	}
	for _, a := range analyzers {
		visit(a)
	}
	return out
}

// factAnalyzers is the part of a closure that must also run on
// dependencies: analyzers with facts and what they require.
func factAnalyzers(all []*analysis.Analyzer) []*analysis.Analyzer {
	var withFacts []*analysis.Analyzer
	for _, a := range all {
		if len(a.FactTypes) > 0 {
			withFacts = append(withFacts, a)
		}
	}
	return closure(withFacts)
}

type node struct {
	unit    *check.Unit
	root    bool
	run     []*analysis.Analyzer
	done    chan struct{}
	results map[*analysis.Analyzer]any
	failed  map[*analysis.Analyzer]bool
	// facts exported by this package's own passes, per analyzer.
	objFacts map[*analysis.Analyzer]map[objKey]analysis.Fact
	pkgFacts map[*analysis.Analyzer]map[reflect.Type]analysis.Fact
	deps     map[*types.Package]bool // transitive imports, built on demand
	depsOnce sync.Once
}

type objKey struct {
	obj types.Object
	t   reflect.Type
}

// Run analyzes the root packages of units.
func Run(g *load.Graph, units map[*load.Package]*check.Unit, o Options) *Result {
	procs := o.Procs
	if procs <= 0 {
		procs = runtime.GOMAXPROCS(0)
	}
	all := closure(o.Analyzers)
	withFacts := factAnalyzers(all)
	enabled := map[*analysis.Analyzer]bool{}
	for _, a := range o.Analyzers {
		enabled[a] = true
	}
	roots := map[*load.Package]bool{}
	for _, r := range g.Roots {
		roots[r] = true
	}
	nodes := map[*load.Package]*node{}
	byTypes := map[*types.Package]*node{}
	// Fact analyzers run on every package a root depends on.
	var mark func(p *load.Package, root bool)
	mark = func(p *load.Package, root bool) {
		if n := nodes[p]; n != nil {
			if root && !n.root {
				n.root, n.run = true, all
			}
			return
		}
		u := units[p]
		if u == nil {
			return
		}
		n := &node{unit: u, root: root, run: withFacts, done: make(chan struct{})}
		if root {
			n.run = all
		}
		nodes[p] = n
		if u.Types != nil {
			byTypes[u.Types] = n
		}
		if len(withFacts) > 0 {
			for _, dep := range p.Imports {
				mark(dep, false)
			}
		}
	}
	for _, r := range g.Roots {
		mark(r, true)
	}
	res := &Result{Time: map[*analysis.Analyzer]time.Duration{}}
	var mu sync.Mutex
	sem := make(chan struct{}, procs)
	var wg sync.WaitGroup
	for p, n := range nodes {
		wg.Go(func() {
			defer close(n.done)
			if len(withFacts) > 0 {
				for _, dep := range p.Imports {
					if dn := nodes[dep]; dn != nil {
						<-dn.done
					}
				}
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			diags, errs, times := runNode(o, n, byTypes, nodes, enabled)
			mu.Lock()
			res.Diagnostics = append(res.Diagnostics, diags...)
			res.Errors = append(res.Errors, errs...)
			for a, d := range times {
				res.Time[a] += d
			}
			mu.Unlock()
		})
	}
	wg.Wait()
	sort.SliceStable(res.Diagnostics, func(i, j int) bool {
		return res.Diagnostics[i].Pos < res.Diagnostics[j].Pos
	})
	return res
}

func runNode(o Options, n *node, byTypes map[*types.Package]*node, nodes map[*load.Package]*node, enabled map[*analysis.Analyzer]bool) ([]Diagnostic, []error, map[*analysis.Analyzer]time.Duration) {
	u := n.unit
	n.results = map[*analysis.Analyzer]any{}
	n.failed = map[*analysis.Analyzer]bool{}
	n.objFacts = map[*analysis.Analyzer]map[objKey]analysis.Fact{}
	n.pkgFacts = map[*analysis.Analyzer]map[reflect.Type]analysis.Fact{}
	var diags []Diagnostic
	var errs []error
	var times map[*analysis.Analyzer]time.Duration
	if o.Timing {
		times = map[*analysis.Analyzer]time.Duration{}
	}
	hasErrors := u.Types == nil || len(u.ParseErrors) > 0 || len(u.TypeErrors) > 0 || u.DepErrors
	for _, a := range n.run {
		if hasErrors && !a.RunDespiteErrors {
			n.failed[a] = true
			continue
		}
		if slices.ContainsFunc(a.Requires, func(r *analysis.Analyzer) bool { return n.failed[r] }) {
			n.failed[a] = true
			continue
		}
		pass := newPass(o, n, a, byTypes, func(d analysis.Diagnostic) {
			if n.root && enabled[a] {
				diags = append(diags, Diagnostic{Pkg: u.Pkg, Analyzer: a, Diagnostic: d})
			}
		})
		var t0 time.Time
		if times != nil {
			t0 = time.Now()
		}
		result, err := runAnalyzer(a, pass)
		if times != nil {
			times[a] += time.Since(t0)
		}
		if err != nil {
			n.failed[a] = true
			if n.root {
				errs = append(errs, fmt.Errorf("%s: %s: %w", u.Pkg.ID, a.Name, err))
			}
			continue
		}
		n.results[a] = result
	}
	return diags, errs, times
}

func runAnalyzer(a *analysis.Analyzer, pass *analysis.Pass) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			buf := make([]byte, 8<<10)
			buf = buf[:runtime.Stack(buf, false)]
			err = fmt.Errorf("panic: %v\n%s", r, buf)
		}
	}()
	return a.Run(pass)
}

func newPass(o Options, n *node, a *analysis.Analyzer, byTypes map[*types.Package]*node, report func(analysis.Diagnostic)) *analysis.Pass {
	u := n.unit
	resultOf := make(map[*analysis.Analyzer]any, len(a.Requires))
	for _, r := range a.Requires {
		resultOf[r] = n.results[r]
	}
	var module *analysis.Module
	if m := u.Pkg.Module; m != nil {
		module = &analysis.Module{Path: m.Path, Version: m.Version, GoVersion: m.GoVersion}
	}
	owner := func(pkg *types.Package) *node {
		if pkg == u.Types {
			return n
		}
		return byTypes[pkg]
	}
	pass := &analysis.Pass{
		Analyzer:     a,
		Fset:         o.Fset,
		Files:        u.Files,
		OtherFiles:   u.Pkg.OtherFiles,
		IgnoredFiles: u.Pkg.Ignored,
		Pkg:          u.Types,
		TypesInfo:    u.Info,
		TypesSizes:   o.Sizes,
		TypeErrors:   u.TypeErrors,
		Module:       module,
		ResultOf:     resultOf,
		Report:       report,
		ReadFile:     os.ReadFile,
	}
	pass.ImportObjectFact = func(obj types.Object, fact analysis.Fact) bool {
		if obj == nil || obj.Pkg() == nil {
			return false
		}
		on := owner(obj.Pkg())
		if on == nil {
			return false
		}
		f, ok := on.objFacts[a][objKey{obj, reflect.TypeOf(fact)}]
		if ok {
			reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(f).Elem())
		}
		return ok
	}
	pass.ExportObjectFact = func(obj types.Object, fact analysis.Fact) {
		if obj.Pkg() != u.Types {
			panic(fmt.Sprintf("%s: exporting a fact for %s, which belongs to another package", a.Name, obj))
		}
		m := n.objFacts[a]
		if m == nil {
			m = map[objKey]analysis.Fact{}
			n.objFacts[a] = m
		}
		m[objKey{obj, reflect.TypeOf(fact)}] = fact
	}
	pass.ImportPackageFact = func(pkg *types.Package, fact analysis.Fact) bool {
		on := owner(pkg)
		if on == nil {
			return false
		}
		f, ok := on.pkgFacts[a][reflect.TypeOf(fact)]
		if ok {
			reflect.ValueOf(fact).Elem().Set(reflect.ValueOf(f).Elem())
		}
		return ok
	}
	pass.ExportPackageFact = func(fact analysis.Fact) {
		m := n.pkgFacts[a]
		if m == nil {
			m = map[reflect.Type]analysis.Fact{}
			n.pkgFacts[a] = m
		}
		m[reflect.TypeOf(fact)] = fact
	}
	pass.AllObjectFacts = func() []analysis.ObjectFact {
		var out []analysis.ObjectFact
		for _, on := range n.visible(byTypes) {
			for k, f := range on.objFacts[a] {
				out = append(out, analysis.ObjectFact{Object: k.obj, Fact: f})
			}
		}
		return out
	}
	pass.AllPackageFacts = func() []analysis.PackageFact {
		var out []analysis.PackageFact
		for _, on := range n.visible(byTypes) {
			for _, f := range on.pkgFacts[a] {
				out = append(out, analysis.PackageFact{Package: on.unit.Types, Fact: f})
			}
		}
		return out
	}
	return pass
}

// visible lists the package itself and every package it imports,
// transitively, that ran analyzers.
func (n *node) visible(byTypes map[*types.Package]*node) []*node {
	out := []*node{n}
	seen := map[*types.Package]bool{n.unit.Types: true}
	var walk func(p *types.Package)
	walk = func(p *types.Package) {
		for _, imp := range p.Imports() {
			if seen[imp] {
				continue
			}
			seen[imp] = true
			if on := byTypes[imp]; on != nil {
				out = append(out, on)
			}
			walk(imp)
		}
	}
	walk(n.unit.Types)
	return out
}
