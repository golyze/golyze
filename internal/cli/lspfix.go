package cli

import (
	"bytes"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/escape"
	"github.com/golyze/golyze/internal/lsp"
	"github.com/golyze/golyze/internal/report"
)

// fixForEditor makes the fixes that golyze run makes, in the text that the editor
// has. lint is a check of the module with the text of files that differ from the
// disk.
func fixForEditor(r lsp.FixRequest, lint func(map[string][]byte) (*passResult, error)) (*lsp.FixResult, error) {
	var notes bytes.Buffer
	f := &fixer{
		dir: r.Dir, only: r.File, unsaved: r.Edited, stderr: &notes, start: time.Now(),
		disk: map[string][]byte{}, now: map[string][]byte{}, dropped: map[ruleIn]bool{},
	}
	maps.Copy(f.disk, r.Edited)
	f.lint = func(fixed map[string][]byte) (*passResult, error) {
		edited := map[string][]byte{}
		maps.Copy(edited, r.Edited)
		maps.Copy(edited, fixed)
		return lint(edited)
	}
	// Not the fixes of the last check: files that are not open can have changed.
	found, err := f.lint(nil)
	if err != nil {
		return nil, err
	}
	f.packages, f.hidden, f.baseline = byID(found.Packages), found.Hidden, len(found.Hidden) > 0
	if r.Finding == nil {
		if err := f.run(found.issues()); err != nil {
			return nil, err
		}
		files, fixed := f.result()
		deleted := f.writeNotes(fixed, f.lostImports())
		return &lsp.FixResult{Files: files, Notes: strings.TrimSpace(notes.String()), Deleted: deleted}, nil
	}
	issues := found.issues()
	i := slices.IndexFunc(issues, func(is report.Issue) bool { return findingOf(is) == *r.Finding })
	if i < 0 {
		return &lsp.FixResult{Refused: "golyze does not find it any more"}, nil
	}
	if removesID(issues[i]) && r.Edited[r.File] != nil {
		// The file changed on disk since the check offered it.
		return &lsp.FixResult{Refused: "the comment can be needed; save the file first"}, nil
	}
	a, err := f.try(issues[i : i+1])
	switch {
	case err != nil:
		return nil, err
	case len(a.broken) > 0:
		return &lsp.FixResult{Refused: brokenBy(a)}, nil
	case len(a.fixed) == 0:
		return &lsp.FixResult{Refused: "it changes nothing"}, nil
	}
	f.now = a.edited
	files, _ := f.result()
	deleted := f.writeNotes(a.fixed, a.lost)
	return &lsp.FixResult{Files: files, Notes: strings.TrimSpace(notes.String()), Deleted: deleted}, nil
}

// brokenBy says what does not type-check after a fix.
func brokenBy(a *attempt) string {
	e := a.firstError(func(string) bool { return true })
	if e == nil {
		return escape.Text(a.broken[0].Path) + " does not type-check with it"
	}
	// The others can have no error but that they import this one.
	i := slices.IndexFunc(a.broken, func(p engine.Package) bool { return p.Dir == filepath.Dir(e.File) })
	return fmt.Sprintf("%s does not type-check with it: %s", escape.Text(a.broken[i].Path), escape.Text(e.Message))
}
