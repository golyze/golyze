package load

import (
	"slices"
	"strings"
)

// Stated is what the listing says of an import, and all that the check of the
// importer reads of the imported package's listing. The importer's cache key
// holds every field, so what a check needs to read belongs here: an edit
// elsewhere can change the rest of a Package without a change of the key.
type Stated struct {
	Name    string // of the package, by which the importer's files refer to it
	Refused string // what is wrong with an import that Package.Imports leaves out
	Unbuilt string // why go cannot build the package, when go has no file of it
	// Broken is why go cannot build the package although it has files, or one that
	// the package needs. ReportedIn are the directories of the packages whose
	// errors tell of it, each followed by a NUL, or "" when none does.
	Broken, ReportedIn string
	// Undownloaded is the module, as path@version, that go could not download, or the
	// directory of a replace directive without one, when that is the reason in Unbuilt or
	// Broken.
	Undownloaded string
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
	s := Stated{Name: d.Name, Broken: d.passes.why, ReportedIn: d.passes.in, Undownloaded: d.passes.undownloaded}
	// Not Built, which would wait for cgo while the keys are computed.
	if len(d.Sources) == 0 {
		s.Unbuilt, s.Undownloaded = d.unbuilt(), d.undownloaded
	}
	return s
}

// unbuilt says why go has no file to build p from. go list gives a package with test
// files no error, which go build does.
func (p *Package) unbuilt() string {
	switch {
	case len(p.Errors) > 0:
		return p.Errors[0]
	case slices.ContainsFunc(p.Ignored, func(f string) bool { return strings.HasSuffix(f, ".go") }):
		return "build constraints exclude all Go files in " + p.Dir
	}
	return "no non-test Go files in " + p.Dir
}

// InCycle reports whether an import of p is refused.
func (p *Package) InCycle() bool { return len(p.refused) > 0 }
