package lsp

import (
	"path/filepath"
	"testing"
)

// The comments that fixes delete are shown once with the answer, not once for
// each time that the fixes are made.
func TestOneMessageForFixesThatAreMadeAgain(t *testing.T) {
	for name, ask := range map[string]func(*fixServer){
		"fix all": (*fixServer).fixAll,
		"quick fix": func(s *fixServer) {
			s.request("codeAction/resolve", map[string]any{"title": "Fix r", "data": Finding{
				File: filepath.Join(s.dir, "a.go"), Line: 3, Column: 5, Level: "error", Rule: "r", Message: "m", Fix: "safe",
			}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := startFixServer(t, "a.go:3: deletes a comment")
			ask(s)
			s.run()
			s.edits("b.go", fileB+"// x\n")
			s.run()
			s.release <- []string{"a.go"}
			// The answer to a request that follows bounds what the first one sent.
			shown := 0
			count := func(m *reply) bool {
				if m.Method == "window/showMessage" {
					shown++
				}
				return m.Method == ""
			}
			s.next(count)
			s.request("shutdown", nil)
			s.next(count)
			if shown != 1 {
				t.Errorf("%d messages, want 1", shown)
			}
		})
	}
}
