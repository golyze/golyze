package load

// Built is what a package is checked from.
type Built struct {
	// GoFiles are the absolute paths of cgo's output, or Package.Sources.
	GoFiles  []string
	Compiled bool // GoFiles are cgo's output
	// CgoErrors say why GoFiles are not cgo's output for a package with RunsCgo.
	CgoErrors []CgoError
	// Headers are what the C compiler read for the files of cgo's, when the
	// load keeps them. With HeadersUnknown they can differ from the headers as
	// they are, so no result of the package can be kept.
	Headers        []Header
	HeadersUnknown bool
}

// Built returns what p is checked from. For a package with RunsCgo it waits
// for the cgo step, which can run in the background, so a caller that needs no
// more than the files as written reads Sources.
func (p *Package) Built() Built {
	p.waitBuilt()
	b := p.built
	if b.GoFiles == nil {
		b.GoFiles = p.Sources
	}
	return b
}

// SetBuilt has p checked from b.
func (p *Package) SetBuilt(b Built) {
	p.waitBuilt()
	p.built = b
}

func (p *Package) waitBuilt() {
	if p.cgoStep != nil {
		<-p.cgoStep
	}
}

// Copy returns a copy of p. It waits as Built does: a copy made while the cgo
// step runs would keep what was there before.
func (p *Package) Copy() *Package {
	p.waitBuilt()
	c := *p
	return &c
}
