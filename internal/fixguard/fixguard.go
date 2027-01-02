// Package fixguard finds the fixes of linters from upstream that would change what
// the code does. An analyzer checks the shape of the code it replaces, and can miss
// that an expression is then evaluated earlier, once instead of each time, or not at
// all, or that a name gets another meaning. Every case here is one that compiles all
// the same, since golyze drops the fixes that do not.
//
// The finding stays, and golyze says why it leaves out the fix.
package fixguard

import (
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/ast/inspector"
)

// Package is the type-checked package that the fixes are for.
type Package struct {
	files []*ast.File
	info  *types.Info
	root  inspector.Cursor
}

func New(files []*ast.File, info *types.Info) *Package {
	return &Package{files: files, info: info}
}

// fix is what a guard looks at.
type fix struct {
	*Package
	edits []analysis.TextEdit
	// at is the innermost node around the place of the finding.
	at inspector.Cursor
}

// guards has, by rule, what finds the reason to leave out a fix. It returns "" for one
// that keeps the behavior, and also for code of a shape that it does not know: a new
// version of an analyzer can report one.
var guards = map[string]func(fix) string{
	"modernize/mapsloop":         mapsLoop,
	"modernize/minmax":           minMax,
	"modernize/stditerators":     stdIterators,
	"modernize/stringscut":       stringsCut,
	"modernize/stringscutprefix": stringsCutPrefix,
}

// Changes says why the edits that a rule suggests for a diagnostic would change what
// the code does, or returns "".
func (p *Package) Changes(rule string, d analysis.Diagnostic, edits []analysis.TextEdit) string {
	guard := guards[rule]
	if guard == nil {
		return ""
	}
	if !p.root.Valid() {
		p.root = inspector.New(p.files).Root()
	}
	at, ok := p.root.FindByPos(d.Pos, max(d.Pos, d.End))
	if !ok {
		return ""
	}
	return guard(fix{p, edits, at})
}
