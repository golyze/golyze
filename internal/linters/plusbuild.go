package linters

import (
	"go/ast"
	"go/build/constraint"
	"go/token"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/modernize"

	"github.com/golyze/golyze/internal/suppress"
)

// The rule proposes to delete only the first of several +build lines. Formatting puts
// that one back, since the others need it, and without formatting go vet reports that
// the rest does not match the //go:build line.
func init() {
	run := modernize.PlusBuildAnalyzer.Run
	modernize.PlusBuildAnalyzer.Run = func(pass *analysis.Pass) (any, error) {
		p := *pass
		p.Report = func(d analysis.Diagnostic) {
			if r, ok := rewriteOf(pass, d); ok {
				fix := d.SuggestedFixes[0]
				fix.TextEdits = withoutPlusBuild(pass.Fset.File(r.file.FileStart), r.file, d.Pos)
				d.SuggestedFixes = []analysis.SuggestedFix{fix}
				d.End = fix.TextEdits[len(fix.TextEdits)-1].End
			}
			pass.Report(d)
		}
		return run(&p)
	}
}

// withoutPlusBuild deletes the +build lines of a file from that at a position on.
func withoutPlusBuild(file *token.File, f *ast.File, from token.Pos) []analysis.TextEdit {
	var edits []analysis.TextEdit
	for _, g := range f.Comments {
		if g.Pos() > f.Package || g == f.Doc { // there it is no constraint
			break
		}
		for i, c := range g.List {
			if c.Pos() < from || !constraint.IsPlusBuild(c.Text) {
				continue
			}
			start, end := c.Pos(), suppress.CommentEnd(file, c)
			if i > 0 {
				start = suppress.CommentEnd(file, g.List[i-1]) // with the line break
			}
			if n := len(edits); n > 0 && edits[n-1].End == start {
				edits[n-1].End = end
				continue
			}
			edits = append(edits, analysis.TextEdit{Pos: start, End: end})
		}
	}
	return edits
}
