package cli

import (
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/golyze/golyze/internal/changed"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/report"
)

// forkPoint is where a change started that lacks commits of the revision it is compared
// with. What the tree differs in from there is what the change did itself.
type forkPoint struct {
	fork    changed.Fork
	repo    *changed.Repo
	diff    *changed.Diff
	renamed *renamedRules
	edits   func() (*changed.Edits, error)
	// leftOut: some lines about the change were left out, since only the revision did
	// what they say.
	leftOut bool
	// findings are the new ones in code that only the revision changed.
	findings []report.Position
}

// findFork returns nil when the change has all commits of the revision, or golyze cannot
// tell where it started.
func findFork(o engine.Options, repo *changed.Repo, ref changed.Reference, records *changedBaseline) (*forkPoint, error) {
	fork, err := repo.Fork(ref)
	if fork == nil || err != nil {
		return nil, err
	}
	p := &forkPoint{fork: *fork, repo: repo}
	if p.diff, err = repo.Diff(fork.Reference); err != nil {
		return nil, err
	}
	if p.renamed, err = records.renamedSince(o, repo, fork.Reference, p.diff); err != nil {
		return nil, err
	}
	p.edits = sync.OnceValues(func() (*changed.Edits, error) {
		edits, err := repo.Edits(fork.Reference, p.diff, p.renamed.text(repo, fork.Reference, p.diff))
		if err == nil {
			// Whether the code at the fork type-checked is not known, and a new name is an edit.
			edits.Checked = func(string) bool { return true }
		}
		return edits, err
	})
	return p, nil
}

// ownLines puts what the change did itself in the place of what the tree differs in from
// the revision, in the lines about weaker configurations, the record and suppressions.
func (p *forkPoint) ownLines(c *comparison, o engine.Options, records *changedBaseline, spell func(string) string) error {
	then := moduleBefore(p.repo, p.fork.Reference, func() (*changed.Diff, error) { return p.diff, nil })
	weaker, recorded := []report.Weaker(nil), []report.RuleCount(nil)
	var err error
	if len(c.weaker) > 0 {
		w := &weakerChange{o: o, repo: p.repo, ref: p.fork.Reference, diff: p.diff, b: records, renamed: p.renamed, moduleBefore: then, lowered: map[string]map[string]string{}, modBefore: map[string]bool{}}
		defer w.close()
		if weaker, err = w.find(); err != nil {
			fmt.Fprintf(o.Warn, "golyze: cannot tell what makes golyze check less at %s: %s\n", p.fork.Name[:hashLength], escape.Text(err.Error()))
			weaker = c.weaker
		} else {
			for i := range weaker {
				weaker[i].Pos.Filename = spell(weaker[i].Pos.Filename)
			}
		}
	}
	if len(c.recorded) > 0 {
		if recorded, err = records.grown(p.repo, p.fork.Reference, then, p.renamed, c.targets.ModuleDirs, o.Rules); err != nil {
			return err
		}
	}
	suppressions := c.suppressions
	if len(suppressions) > 0 {
		own, err := c.suppressionsSince(p.fork.Reference, p.diff, p.renamed.text(p.repo, p.fork.Reference, p.diff))
		if err != nil {
			return err
		}
		suppressions = slices.DeleteFunc(slices.Clone(suppressions), func(s changed.Suppression) bool {
			return !slices.ContainsFunc(own, func(o changed.Suppression) bool { return o.File == s.File && o.Line == s.Line && o.Column == s.Column })
		})
	}
	p.leftOut = !slices.Equal(weaker, c.weaker) || !slices.Equal(recorded, c.recorded) || len(suppressions) < len(c.suppressions)
	c.weaker, c.recorded, c.suppressions = weaker, recorded, suppressions
	return nil
}

// ownFindings takes out of the new findings those in code that only the revision changed.
// The change brings none of them back, and those that count as new are kept in findings.
// since has the edits since the revision.
func (p *forkPoint) ownFindings(since *changed.Edits, news []report.Issue, back map[report.Issue]*changed.Origin) ([]report.Issue, error) {
	edits, err := p.edits()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(news, func(is report.Issue) bool {
		if !since.Wrote(is) || edits.Wrote(is) {
			return false
		}
		if back[is] != nil {
			p.leftOut = true
		} else if is.Level != config.Shadow.String() {
			p.findings = append(p.findings, report.Position{Filename: is.Pos.Filename, Line: is.Pos.Line, Column: is.Pos.Column})
		}
		return true
	}), nil
}

// writeBehind says that the change lacks commits of the revision, when that decides what
// the run shows.
func (c *comparison) writeBehind(w io.Writer, rel func(string) string) {
	b := c.behind()
	if b == nil {
		return
	}
	that, it := "that commit", "it"
	if b.Commits > 1 {
		that, it = "those commits", "they"
	}
	fmt.Fprintf(w, "this branch does not have %s of %s", count(b.Commits, "commit"), escape.Text(c.reference.Name))
	if c.fork.leftOut {
		fmt.Fprintf(w, ", and lines about what only %s changed are left out", that)
		that = it
	}
	if n := len(b.Findings); n > 0 {
		are := "are"
		if n == 1 {
			are = "is"
		}
		fmt.Fprintf(w, ", and %s %s in code that only %s changed (%s)", count(n, "finding"), are, that, placesOf(b.Findings, rel))
	}
	fmt.Fprintf(w, "; to compare with where the branch started, pass --new=%s\n", b.MergeBase[:hashLength])
}

// behind is what writeBehind says, or nil.
func (c *comparison) behind() *report.Behind {
	if c.fork == nil || !c.fork.leftOut && len(c.fork.findings) == 0 {
		return nil
	}
	return &report.Behind{Commits: c.fork.fork.Lacks, MergeBase: c.fork.fork.Commit, Findings: c.fork.findings}
}
