package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
)

// fakeFixer has a file with the text and a lint in place of golyze's.
func fakeFixer(t *testing.T, text string, lint func(name string, text string) *passResult) (f *fixer, name string, stderr *bytes.Buffer) {
	t.Helper()
	name, stderr = filepath.Join(t.TempDir(), "a.go"), &bytes.Buffer{}
	if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	runs := 0
	return &fixer{
		stderr: stderr, start: time.Now(), disk: map[string][]byte{}, now: map[string][]byte{}, dropped: map[ruleIn]bool{},
		lint: func(edited map[string][]byte) (*passResult, error) {
			if runs++; runs > 100 {
				t.Fatal("golyze does not stop linting")
			}
			text := text
			if now, ok := edited[name]; ok {
				text = string(now)
			}
			return lint(name, text), nil
		},
	}, name, stderr
}

func swap(name, rule, text string) report.Issue {
	is := report.Issue{Rule: rule, Level: "error"}
	is.Pos.Filename = name
	is.SetFix(&report.Fix{Safe: true, Edits: []report.Edit{{File: name, Start: 0, End: 1, Text: text}}})
	return is
}

// Someone else can break a package that the fixes have nothing to do with.
func TestFixerWithoutARuleAtFault(t *testing.T) {
	f, name, stderr := fakeFixer(t, "x", func(name, text string) *passResult {
		return &passResult{Packages: []engine.Package{
			{ID: "a", Path: "a", Dir: filepath.Dir(name), Root: true},
			{ID: "b", Path: "b", Dir: "/b", Root: true, Untyped: text != "x"},
		}}
	})
	err := f.run([]report.Issue{swap(name, "r", "y")})
	if err == nil || !strings.HasPrefix(err.Error(), "b no longer type-checks") || stderr.Len() > 0 {
		t.Errorf("error %v, stderr %s", err, stderr)
	}
}

// Only the first pass has the files where they are, so what a later one says
// of a suppression comment can be wrong.
func TestFixerWithASuppressionThatSeemsUnused(t *testing.T) {
	f, name, _ := fakeFixer(t, "x", func(name, text string) *passResult {
		is := swap(name, linters.UnusedSuppression, "z")
		return &passResult{Issues: []report.Issue{is}, Fixes: map[int]*report.Fix{0: is.Fix()}}
	})
	if err := f.run([]report.Issue{swap(name, "r", "y")}); err != nil {
		t.Fatal(err)
	}
	if files, fixed := f.result(); len(files) != 1 || string(files[0].After) != "y" || len(fixed) != 1 {
		t.Errorf("files %v, fixed %v", files, fixed)
	}
}

// So its fix goes before one that it meets.
func TestFixerRemovesSuppressionsFirst(t *testing.T) {
	f, name, _ := fakeFixer(t, "x", func(string, string) *passResult { return &passResult{} })
	if err := f.run([]report.Issue{swap(name, "r", "y"), swap(name, linters.UnusedSuppression, "z")}); err != nil {
		t.Fatal(err)
	}
	if files, fixed := f.result(); len(files) != 1 || string(files[0].After) != "z" || len(fixed) != 1 {
		t.Errorf("files %v, fixed %v", files, fixed)
	}
}

// Fixes that undo each other end up with the text there was, so nothing was
// fixed.
func TestFixerWithFixesThatUndoEachOther(t *testing.T) {
	f, name, stderr := fakeFixer(t, "x", func(name, text string) *passResult {
		is := swap(name, "forth", "y")
		if text == "y" {
			is = swap(name, "back", "x")
		}
		return &passResult{Issues: []report.Issue{is}, Fixes: map[int]*report.Fix{0: is.Fix()}}
	})
	if err := f.run([]report.Issue{swap(name, "forth", "y")}); err != nil {
		t.Fatal(err)
	}
	if files, fixed := f.result(); len(files)+len(fixed) > 0 || !strings.Contains(stderr.String(), "run the command again") {
		t.Errorf("files %v, fixed %v, stderr %s", files, fixed, stderr)
	}
}
