package cli

import (
	"fmt"
	"io"
	"slices"

	"github.com/golyze/golyze/internal/baseline"
	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// hashLength is how much of the hash of a commit the output has.
const hashLength = 12

// lookBack is changed.Repo.BroughtBack, with a warning when the clone lacks the history to
// tell.
func lookBack(repo *changed.Repo, ref changed.Reference, edits *changed.Edits, sought []changed.Sought, warn io.Writer) map[report.Issue]*changed.Origin {
	if len(sought) == 0 {
		return nil
	}
	found, whole := repo.BroughtBack(ref, edits, sought)
	if !whole && len(found) < len(sought) {
		fmt.Fprintf(warn, "golyze: cannot tell whether the change only brings back code that the baseline had findings for: this clone lacks a part of the history before %s; fetch all of it, without a depth or a filter\n", ref.Name)
	}
	return found
}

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
	for _, b := range back {
		are, findings := "are", "these findings"
		if len(b.Findings) == 1 {
			are, findings = "is", "this finding"
		}
		fmt.Fprintf(w, "%s %s not new (%s): the change brings back code that %s had with %s in the baseline, until %s changed it\n",
			count(len(b.Findings), "finding"), are, placesOf(b.Findings, rel), b.Commit[:hashLength], findings, b.Until[:hashLength])
	}
}

// lostEntry is the entry of a refused violation in code that the branch had with it, while
// the file of its rule was in conflict.
type lostEntry struct {
	until string // the commit that changed the code
	edit  string // what puts the entry back
}

// lostEntries returns those of the refused violations. Nothing puts them back by itself,
// since the change can also have written old code again.
func (u *recordUpdate) lostEntries(rel func(string) string) map[report.Issue]lostEntry {
	out := map[report.Issue]lostEntry{}
	for _, m := range u.modules {
		var sought []changed.Sought
		edits := map[baseline.Entry]string{}
		found := u.now.Entries()[m.dir]
		for _, is := range m.refused {
			_, e, _ := u.now.EntryOf(is)
			i := slices.IndexFunc(m.record.Conflicts, func(path string) bool {
				rule, err := m.record.RuleOf(path)
				return err == nil && rule == e.Rule
			})
			if i < 0 {
				continue
			}
			sought = append(sought, changed.Sought{Issue: is, Module: m.dir, Entry: e, Count: found[e]})
			file, line := rel(m.record.Conflicts[i]), baseline.Line(e, found[e])
			edits[e] = "write the line " + line + " into "
			if n := m.want[e]; n > 0 {
				edits[e] = "change the line " + baseline.Line(e, n) + " to " + line + " in "
			}
			edits[e] += escape.Text(file) + ", run git add " + escape.Text(baseline.ShellQuote(file))
		}
		if len(sought) == 0 {
			continue
		}
		back := lookBack(u.change.repo, u.change.reference, u.change.edits, sought, u.stderr)
		// The number stands for all that the code has, so one new violation among them
		// keeps the rest from passing with it.
		for _, s := range sought {
			if back[s.Issue] == nil {
				delete(edits, s.Entry)
			}
		}
		for _, s := range sought {
			if edit := edits[s.Entry]; edit != "" {
				out[s.Issue] = lostEntry{back[s.Issue].Until[:hashLength], edit}
			}
		}
	}
	return out
}
