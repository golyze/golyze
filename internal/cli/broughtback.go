package cli

import (
	"fmt"
	"io"
	"slices"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/report"
)

// describeBroughtBack returns those of the findings that the change brings back, by the
// commit that had them.
func describeBroughtBack(found []report.Issue, back map[report.Issue]*changed.Origin) []report.BroughtBack {
	var out []report.BroughtBack
	for _, is := range found {
		from := back[is]
		if from == nil {
			continue
		}
		i := slices.IndexFunc(out, func(b report.BroughtBack) bool { return b.Commit == from.Commit && b.Until == from.Until })
		if i < 0 {
			i = len(out)
			out = append(out, report.BroughtBack{Commit: from.Commit, Until: from.Until})
		}
		out[i].Findings = append(out[i].Findings, report.Position{Filename: is.Pos.Filename, Line: is.Pos.Line, Column: is.Pos.Column})
	}
	return out
}

// writeBroughtBack names the commit, by which a reviewer can tell a revert from old code
// that was written again.
func writeBroughtBack(w io.Writer, back []report.BroughtBack, rel func(string) string) {
	const short = 12
	for _, b := range back {
		are, findings := "are", "these findings"
		if len(b.Findings) == 1 {
			are, findings = "is", "this finding"
		}
		fmt.Fprintf(w, "%s %s not new (%s): the change brings back code that %s had with %s in the baseline, until %s changed it\n",
			count(len(b.Findings), "finding"), are, placesOf(b.Findings, rel), b.Commit[:short], findings, b.Until[:short])
	}
}
