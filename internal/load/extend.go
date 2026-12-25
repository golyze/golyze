package load

import "maps"

// Extend adds the packages at the import paths and what they import to g, as
// dependencies that nothing in g imports. One that go does not find is added
// with go's reason in Errors and without files. They stay in g.Listing.
func (g *Graph) Extend(o Options, paths []string) error {
	// The files of cgo come in the background, into the maps of g.
	if err := g.WaitCgo(); err != nil {
		return err
	}
	o.Patterns, o.Tests, o.AsyncCgo, o.EarlyCgo, o.Dependencies = paths, false, false, false, true
	more, err := Load(o)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, l := range g.listed {
		known[l.ImportPath] = true
	}
	for _, l := range more.listed {
		if !known[l.ImportPath] {
			l.DepOnly = true
			g.listed = append(g.listed, l)
		}
	}
	var added []*Package
	for _, p := range more.Packages {
		if g.ByID[p.ID] == nil {
			p.Target = false
			added = append(added, p)
		}
	}
	for id, p := range more.ByID {
		if g.ByID[id] == nil {
			g.ByID[id] = p
		}
	}
	for _, p := range added {
		for i, d := range p.Imports {
			p.Imports[i] = g.ByID[d.ID]
		}
	}
	g.Packages = append(g.Packages, added...)
	if g.lacksCgo == nil {
		g.lacksCgo = map[*Package]bool{}
	}
	maps.Copy(g.lacksCgo, more.lacksCgo)
	// A graph without a package of the standard library does not know it.
	if g.Toolchain == "" {
		g.Toolchain = more.Toolchain
		for _, p := range g.Packages {
			p.toolchain = g.Toolchain
		}
	}
	return nil
}
