package load

import (
	"slices"
	"strings"
)

// refuseCycles takes import cycles apart, so that whatever walks the graph
// ends: the imports of a cycle go from Package.Imports to Package.Refused.
//
// All imports of a cycle are refused, not only one as go does. A run that
// looks at one package of the cycle, or at what a branch added, then has one
// to report. Of the cycles that share an import the shortest is enough: one
// import between distant packages can close thousands.
//
// Nothing is reported for a package that no pattern matched. The imports that
// lead to a cycle of such packages are refused where a target has them.
func refuseCycles(g *Graph) {
	pos := make(map[*Package]int, len(g.Packages))
	for i, p := range g.Packages {
		pos[p] = i
	}
	if !slices.ContainsFunc(g.Packages, func(p *Package) bool {
		return slices.ContainsFunc(p.Imports, func(d *Package) bool { return pos[d] >= pos[p] })
	}) {
		return
	}
	// go copies a target that a test recompiles, and the copy says the same.
	target := func(p *Package) bool {
		plain := g.ByID[p.PkgPath]
		return p.Target || plain != nil && plain.Target
	}
	unseen := map[*Package]string{} // leads to this cycle, which has no target
	for again := true; again; {
		again = false
		g.Packages = importOrder(g.Packages, func(group []*Package) {
			cycle := shortestCycle(group)
			if cycle == nil {
				return
			}
			again = true
			seen := slices.ContainsFunc(cycle, target)
			for i, p := range cycle {
				why := describeCycle(slices.Concat(cycle[i:], cycle[:i]))
				p.refuse(cycle[(i+1)%len(cycle)], why)
				if !seen {
					unseen[p] = why
				}
			}
		})
	}
	for _, p := range g.Packages {
		for _, d := range slices.Clone(p.Imports) {
			switch why := unseen[d]; {
			case why == "":
			case target(p):
				p.refuse(d, why)
			case unseen[p] == "":
				unseen[p] = why
			}
		}
	}
}

// refuse takes d out of what p imports.
func (p *Package) refuse(d *Package, why string) {
	p.Imports = slices.DeleteFunc(p.Imports, func(q *Package) bool { return q == d })
	if p.Refused == nil {
		p.Refused = map[string]string{}
	}
	for _, path := range p.SrcImports {
		if p.ImportMap[path] == d.ID {
			p.Refused[path] = why
		}
	}
}

func describeCycle(cycle []*Package) string {
	var b strings.Builder
	b.WriteString("import cycle not allowed: ")
	for _, p := range cycle {
		b.WriteString(p.PkgPath + " imports ")
	}
	return b.String() + cycle[0].PkgPath
}

// shortestCycle returns packages of which each imports the next, and the last
// the first, or nil when those of the group do not import each other.
func shortestCycle(group []*Package) []*Package {
	in := make(map[*Package]bool, len(group))
	for _, p := range group {
		in[p] = true
	}
	var best []*Package
	for _, start := range group {
		importer := map[*Package]*Package{}
		level := []*Package{start}
		for n := 1; len(level) > 0 && importer[start] == nil && (best == nil || n < len(best)); n++ {
			var next []*Package
			for _, p := range level {
				for _, d := range p.Imports {
					if in[d] && importer[d] == nil {
						importer[d] = p
						next = append(next, d)
					}
				}
			}
			level = next
		}
		if importer[start] == nil {
			continue
		}
		best = []*Package{start}
		for p := importer[start]; p != start; p = importer[p] {
			best = append(best, p)
		}
		slices.Reverse(best)
	}
	return best
}

// importOrder returns the packages with each after those it imports. It calls
// visit with every group of packages that import each other, directly or not,
// which most often is a single one (Tarjan's algorithm).
func importOrder(pkgs []*Package, visit func(group []*Package)) []*Package {
	var out, stack []*Package
	index, low := map[*Package]int{}, map[*Package]int{}
	done := map[*Package]bool{}
	var walk func(p *Package)
	walk = func(p *Package) {
		index[p] = len(index) + 1
		low[p] = index[p]
		stack = append(stack, p)
		for _, d := range p.Imports {
			if index[d] == 0 {
				walk(d)
				low[p] = min(low[p], low[d])
			} else if !done[d] {
				low[p] = min(low[p], index[d])
			}
		}
		if low[p] != index[p] {
			return
		}
		i := slices.Index(stack, p)
		group := slices.Clone(stack[i:])
		stack = stack[:i]
		for _, q := range group {
			done[q] = true
		}
		out = append(out, group...)
		visit(group)
	}
	for _, p := range pkgs {
		if index[p] == 0 {
			walk(p)
		}
	}
	return out
}
