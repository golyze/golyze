package cli

import (
	"path/filepath"
	"testing"
)

// Neovim drops what it shows for a file when it unloads the buffer, so the
// server has to send the findings of a closed file again.
func TestLSPShowsAClosedFile(t *testing.T) {
	const a = "package a\n\nvar A interface{}\n\nfunc f()\n"
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  modernize/any: warning\n  govet/asmdecl: error\n",
		"a.go":         a,
		"a.s":          "TEXT ·f(SB),4,$0-8\n\tRET\n",
		"b.go":         "package a\n\nvar B interface{}\n",
	})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path, asm := filepath.Join(dir, "a.go"), filepath.Join(dir, "a.s")
	e.opens(filepath.Join(dir, "b.go"), "package a\n\nvar B interface{}\n")
	// drops closes a file as Neovim does.
	drops := func(path string) {
		t.Helper()
		delete(e.files, path)
		e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
	}
	for _, p := range []string{path, asm} {
		e.opens(p, "")
		if p == path {
			e.edits(p, a)
		}
		e.settle()
		drops(p)
		e.settle()
		e.wantRun(dir, nil)
	}
	// Edits that are thrown away with the buffer moved the finding.
	e.opens(path, a)
	e.edits(path, "package a\n\n// x\nvar A interface{}\n\nfunc f()\n")
	e.settle()
	drops(path)
	for len(e.files[path]) == 0 {
		e.receive()
	}
	if line := e.files[path][0].Range.Start.Line; line != 2 {
		t.Errorf("the finding is on line %d after the close, want 3", line+1)
	}
	e.settle()
	e.wantRun(dir, nil)
}
