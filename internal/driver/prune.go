package driver

import (
	"go/ast"
	"slices"
	"strconv"

	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/load"
)

// planPrune marks which packages are needed whatever their importers'
// sources show, and which may be checked against part of their imports.
// It returns, for each package that is not known to be needed, its
// importers: its parse waits for theirs, which tell whether one needs it.
// A package is known to be needed when it is a source, or a package
// known to be needed that keeps all its imports imports it. Without
// prune every package is known to be needed.
func planPrune(order []*load.Package, nodes map[*load.Package]*node, sources []*load.Package, prune bool) map[*load.Package][]*load.Package {
	keepsAll := func(n *node) bool {
		p := n.unit.Pkg
		return n.root || p.Standard || n.export != nil || p.Cgo || n.source != nil && n.source.root || n.unit.Mode == check.ModeFull && n.of == nil
	}
	var visit func(p *load.Package)
	visit = func(p *load.Package) {
		n := nodes[p]
		if n == nil || n.static {
			return
		}
		n.static = true
		if !prune || keepsAll(n) {
			for _, d := range p.Imports {
				visit(d)
			}
		}
	}
	for _, p := range sources {
		visit(p)
	}
	for _, n := range nodes {
		// A unit for the bodies of a package is needed as the package is. It
		// tells itself which imports the bodies refer to.
		n.static = n.static || n.of != nil && n.of.static
	}
	importers := map[*load.Package][]*load.Package{}
	for _, p := range order {
		n := nodes[p]
		n.prunable = prune && !keepsAll(n)
		for _, d := range p.Imports {
			if dn := nodes[d]; dn != nil && !dn.static {
				importers[d] = append(importers[d], p)
			}
		}
	}
	for p, n := range nodes {
		if n.of != nil && !n.static {
			importers[p] = importers[n.of.unit.Pkg]
		}
	}
	return importers
}

// needed reports whether a package is needed: it is known to be, or one
// of its importers, all parsed by now, is needed and refers to it.
func (n *node) needed(importers []*load.Package, nodes map[*load.Package]*node) bool {
	if n.static {
		return true
	}
	p := n.unit.Pkg
	if n.of != nil {
		p = n.of.unit.Pkg
	}
	for _, d := range importers {
		dn := nodes[d]
		if !dn.skipped && (!dn.pruned || slices.Contains(dn.kept, p)) {
			return true
		}
	}
	return false
}

func (n *node) imports() []*load.Package {
	if n.pruned {
		return n.kept
	}
	return n.unit.Pkg.Imports
}

// keptImports lists the packages a parsed unit's files refer to by name:
// below ModeFull the bodies were blanked, so an import used only in
// function bodies is left out. Dot imports are always kept.
func keptImports(g *load.Graph, u *check.Unit) []*load.Package {
	p := u.Pkg
	var kept []*load.Package
	seen := map[*load.Package]bool{}
	imported := map[*load.Package]bool{}
	for _, d := range p.Imports {
		imported[d] = true
	}
	for _, f := range u.Files {
		// Local name of each import still to be found, so the walk stops
		// once all are, and a file without imports (tables) is not walked.
		want := map[string][]*load.Package{}
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			id, ok := p.ImportMap[path]
			if !ok {
				id = path
			}
			dep := g.ByID[id]
			if !imported[dep] {
				continue
			}
			name := dep.Name
			if spec.Name != nil {
				name = spec.Name.Name
			}
			switch name {
			case "_":
			case ".":
				if !seen[dep] {
					seen[dep] = true
					kept = append(kept, dep)
				}
			default:
				want[name] = append(want[name], dep)
			}
		}
		if len(want) == 0 {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if len(want) == 0 {
				return false
			}
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok {
					for _, dep := range want[id.Name] {
						if !seen[dep] {
							seen[dep] = true
							kept = append(kept, dep)
						}
					}
					delete(want, id.Name)
				}
			}
			return true
		})
	}
	return kept
}
