package load

import "slices"

// Stated is what the listing says of an import, and all that the check of the
// importer reads of the imported package's listing. The importer's cache key
// holds every field, so what a check needs to read belongs here: an edit
// elsewhere can change the rest of a Package without a change of the key.
type Stated struct {
	Name    string // of the package, by which the importer's files refer to it
	Refused string // what is wrong with an import that Package.Imports leaves out
	Unbuilt string // why go cannot build the package, when go has no file of it
}

// Import returns the package that p imports as path, or nil when go listed none
// or the import is refused.
func (p *Package) Import(path string) *Package {
	id, ok := p.ImportMap[path]
	if !ok {
		id = path
	}
	i := slices.IndexFunc(p.Imports, func(d *Package) bool { return d.ID == id })
	if i < 0 {
		return nil
	}
	return p.Imports[i]
}

// Stated returns what the listing says of the import path of p.
func (p *Package) Stated(path string) Stated {
	d := p.Import(path)
	if d == nil {
		return Stated{Refused: p.refused[path]}
	}
	s := Stated{Name: d.Name}
	// Not Built, which would wait for cgo while the keys are computed.
	if len(d.Sources) == 0 && len(d.Errors) > 0 {
		s.Unbuilt = d.Errors[0]
	}
	return s
}

// InCycle reports whether an import of p is refused.
func (p *Package) InCycle() bool { return len(p.refused) > 0 }
