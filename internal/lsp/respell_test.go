package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/golyze/golyze/internal/fix"
	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
)

// renameServer is a server with a.go open, of which each check reports the name
// that the disk lists, and runs what the test does in it before.
func renameServer(t *testing.T, during func(check int, path, renamed string) error) *fixServer {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": "module m\n", ".golyze.yaml": "rules: {}\n", "a.go": fileA} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	path, renamed := filepath.Join(dir, "a.go"), filepath.Join(dir, "A.go")
	lettercasetest.Need(t, renamed)
	s := &fixServer{t: t, dir: dir}
	checks := 0
	s.serve(Options{
		Check: func(context.Context, Request) (*Result, error) {
			checks++
			if err := during(checks, path, renamed); err != nil {
				return nil, err
			}
			return &Result{Findings: []Finding{{File: spelled(path), Line: 3, Column: 5, Level: "error", Rule: "r", Message: "m", Fix: "safe"}}}, nil
		},
		Fix: func(_ context.Context, r FixRequest) (*FixResult, error) {
			before, err := r.Edited[r.File], error(nil)
			if before == nil {
				before, err = os.ReadFile(r.File)
			}
			return &FixResult{Files: []fix.File{{Name: r.File, Before: before, After: append(before, "// fixed\n"...)}}}, err
		},
	})
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": s.uri("a.go"), "version": 1, "text": fileA}})
	return s
}

// published reads the next list of findings, which has to be for name and have
// this many.
func (s *fixServer) published(name string, findings int) {
	s.t.Helper()
	m := s.next(func(m *reply) bool { return m.Method == "textDocument/publishDiagnostics" })
	var p struct {
		URI         string
		Diagnostics []diagnostic
	}
	if err := json.Unmarshal(m.Params, &p); err != nil {
		s.t.Fatal(err)
	}
	if p.URI != s.uri(name) || len(p.Diagnostics) != findings {
		s.t.Fatalf("%d findings are sent for %s, want %d for %s", len(p.Diagnostics), p.URI, findings, s.uri(name))
	}
}

// The check that began before the rename reports the new name, as one that
// began after it does.
func TestLetterCaseRenameDuringACheck(t *testing.T) {
	s := renameServer(t, func(check int, path, renamed string) error {
		if check == 1 {
			return os.Rename(path, renamed)
		}
		return nil
	})
	s.published("a.go", 1)
}

// Without a check that succeeds after the rename, the findings that the editor
// has are of the check before it.
func TestQuickFixAfterALetterCaseRename(t *testing.T) {
	s := renameServer(t, func(check int, _, _ string) error {
		if check > 1 {
			return errors.New("broken")
		}
		return nil
	})
	s.published("a.go", 1)
	if err := os.Rename(filepath.Join(s.dir, "a.go"), filepath.Join(s.dir, "A.go")); err != nil {
		t.Fatal(err)
	}
	s.notify("textDocument/didSave", map[string]any{"textDocument": map[string]any{"uri": s.uri("a.go")}})
	s.next(func(m *reply) bool { return m.Method == "window/showMessage" })
	s.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": s.uri("a.go")}, "context": map[string]any{"only": []string{quickFix}},
		"range": map[string]any{"start": map[string]any{"line": 0}, "end": map[string]any{"line": 9}},
	})
	var actions []json.RawMessage
	if err := json.Unmarshal(s.response().Result, &actions); err != nil || len(actions) != 1 {
		t.Fatalf("the quick fixes are %s, want one: %v", actions, err)
	}
	s.request("codeAction/resolve", actions[0])
	var resolved struct{ Edit *workspaceEdit }
	if err := json.Unmarshal(s.response().Result, &resolved); err != nil {
		t.Fatal(err)
	}
	if e := resolved.Edit; e == nil || len(e.DocumentChanges) != 1 || e.DocumentChanges[0].TextDocument.URI != s.uri("a.go") {
		t.Errorf("the quick fix has the edit %+v, want one of %s", e, s.uri("a.go"))
	}
}

// An editor can open a file by its new name before it closes the old one.
func TestOpenByTheNewNameAfterALetterCaseRename(t *testing.T) {
	s := renameServer(t, func(int, string, string) error { return nil })
	s.published("a.go", 1)
	if err := os.Rename(filepath.Join(s.dir, "a.go"), filepath.Join(s.dir, "A.go")); err != nil {
		t.Fatal(err)
	}
	text := fileA + "// Unsaved.\n"
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": s.uri("A.go"), "version": 1, "text": text}})
	s.published("a.go", 0)
	s.published("A.go", 1)
	s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.uri("a.go")}})
	s.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": s.uri("A.go")}, "context": map[string]any{"only": []string{fixAll}},
	})
	var actions []codeAction
	if err := json.Unmarshal(s.response().Result, &actions); err != nil || len(actions) != 1 {
		t.Fatalf("A.go is not open any more: %+v %v", actions, err)
	}
}
