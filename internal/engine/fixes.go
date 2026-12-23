package engine

import (
	"bytes"
	"cmp"
	"encoding/gob"
	"fmt"
	"go/ast"
	"go/token"
	"slices"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cache"
	"github.com/golyze/golyze/internal/check"
	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// checkFixable returns an error for an entry of golyze.yaml that says whether
// the fixes of a rule without any are safe. A nil check may be a Go rule that
// this golyze was not built with.
func checkFixable(c *config.Config, chk *linters.Check) error {
	if chk == nil || chk.Fixable {
		return nil
	}
	entries, _ := ruleEntries(c, chk.ID())
	for _, e := range entries {
		if e.Fix != "" {
			return fmt.Errorf("%s: %s offers no fixes, so it cannot have the key `fix`", entryPlace(e), chk.ID())
		}
	}
	return nil
}

// fixOf returns the fix that a diagnostic offers for a finding in file, or
// nil. The first of several counts, as for the tools of go/analysis. One
// without edits is advice or a hint, and no fix.
func fixOf(c *config.Config, u *check.Unit, fset *token.FileSet, chk *linters.Check, d analysis.Diagnostic, file string) *report.Fix {
	i := slices.IndexFunc(d.SuggestedFixes, func(f analysis.SuggestedFix) bool { return len(f.TextEdits) > 0 })
	if i < 0 {
		return nil
	}
	fix := &report.Fix{}
	for _, e := range d.SuggestedFixes[i].TextEdits {
		edit, ok := editOf(c, u, fset, e)
		if !ok {
			return nil
		}
		fix.Edits = append(fix.Edits, edit)
	}
	// Stable, because insertions at one place are in the order to insert.
	slices.SortStableFunc(fix.Edits, func(a, b report.Edit) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Start, b.Start), cmp.Compare(a.End, b.End))
	})
	for i, e := range fix.Edits[1:] {
		if prev := fix.Edits[i]; prev.File == e.File && e.Start < prev.End {
			return nil
		}
	}
	fix.Safe = isSafe(c, chk, file)
	return fix
}

func isSafe(c *config.Config, chk *linters.Check, file string) bool {
	rule, _ := c.RuleFor(chk.ID(), file)
	return rule.Fix == config.FixSafe || rule.Fix == "" && chk.SafeFixes(rule.Options)
}

// editOf places an edit in the file as written. It reports false for one in a
// file that golyze reports nothing in: one of another package, cgo's output,
// a generated file, or one that ignores matches.
func editOf(c *config.Config, u *check.Unit, fset *token.FileSet, e analysis.TextEdit) (report.Edit, bool) {
	f := fset.File(e.Pos)
	if f == nil || !slices.Contains(u.Pkg.Sources, f.Name()) || c.Ignored(f.Name()) {
		return report.Edit{}, false
	}
	if slices.ContainsFunc(u.Files, func(a *ast.File) bool { return fset.File(a.Package) == f && ast.IsGenerated(a) }) {
		return report.Edit{}, false
	}
	end, eof := e.End, token.Pos(f.Base()+f.Size())
	switch {
	case !end.IsValid():
		end = e.Pos
	case end < e.Pos || end > eof+10:
		return report.Edit{}, false
	case end > eof:
		// go/ast computes some ends to be slightly past the file's
		// (https://go.dev/issue/71659).
		end = eof
	}
	return report.Edit{File: f.Name(), Start: f.Offset(e.Pos), End: f.Offset(end), Text: string(e.NewText)}, true
}

// storedFix is the fix of the issue at an index.
type storedFix struct {
	Issue int
	Fix   *report.Fix
}

// encodeFixes returns the fixes of issues, or nil when none has one.
func encodeFixes(issues []report.Issue) []byte {
	var fixes []storedFix
	for i, is := range issues {
		if f := is.Fix(); f != nil {
			fixes = append(fixes, storedFix{i, f})
		}
	}
	if len(fixes) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if gob.NewEncoder(&buf).Encode(fixes) != nil {
		return nil
	}
	return buf.Bytes()
}

// attachFixes gives the issues the fixes that encodeFixes took from the same
// list. It reports false when it cannot read them.
func attachFixes(issues []report.Issue, data []byte) bool {
	if len(data) == 0 {
		return true
	}
	var fixes []storedFix
	if gob.NewDecoder(bytes.NewReader(data)).Decode(&fixes) != nil {
		return false
	}
	for _, f := range fixes {
		if f.Issue >= len(issues) {
			return false
		}
		issues[f.Issue].SetFix(f.Fix)
	}
	return true
}

// keepFixes stores the fixes of the run's issues. It fails like the rest of
// the manifest: the next run that needs them finds none and lints again.
func (m *manifest) keepFixes(store *cache.Store) {
	if data := encodeFixes(m.Issues); data != nil {
		m.Fixes = cache.NewHasher("fixes").Bytes(data).Sum()
		_ = store.Put(cache.Fixes, m.Fixes, data)
	}
}

// readFixes gives the run's issues the fixes that keepFixes stored. It
// reports false when they are gone.
func (m *manifest) readFixes(store *cache.Store) bool {
	if m.Fixes == (cache.Key{}) {
		return true
	}
	data, ok := store.Get(cache.Fixes, m.Fixes)
	return ok && attachFixes(m.Issues, data)
}
