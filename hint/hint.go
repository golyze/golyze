// Package hint lets a go/analysis analyzer say what to do instead of what it
// reports. golyze prints the hint after the message:
//
//	pass.Report(hint.Attach(analysis.Diagnostic{
//		Pos:     call.Pos(),
//		Message: "do not call time.Now",
//	}, "use clock.Now so tests can control time"))
//
// The analyzer stays an ordinary one. Other drivers report the same message,
// and may leave the hint out.
package hint

import (
	"strings"

	"golang.org/x/tools/go/analysis"
)

// prefix marks the suggested fix that holds a hint. golyze looks for it
// without importing this package, and a rule keeps the version of the package
// that its go.mod names, so another prefix would lose the hints of every rule
// already written.
const prefix = "hint: "

// Attach returns d with text as its hint, in place of one attached before. It
// leaves the fixes that d shares with the caller as they are.
//
// The hint travels as a suggested fix without edits, after those of d. It is
// not related information, because golangci-lint reports each of those as an
// issue of its own.
func Attach(d analysis.Diagnostic, text string) analysis.Diagnostic {
	fixes := make([]analysis.SuggestedFix, 0, len(d.SuggestedFixes)+1)
	for _, f := range d.SuggestedFixes {
		if len(f.TextEdits) > 0 || !strings.HasPrefix(f.Message, prefix) {
			fixes = append(fixes, f)
		}
	}
	d.SuggestedFixes = append(fixes, analysis.SuggestedFix{Message: prefix + text})
	return d
}
