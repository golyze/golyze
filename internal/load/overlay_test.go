package load

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// golyze reads the disk, so a run must not pass on code that -overlay replaces.
func TestOverlayInGoFlags(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", "a/a.go": "package a\n", "b/b.go": "package b\n",
		"text": "package b\n", "asm": "\n",
	} {
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ overlay, pattern, refused string }{
		{`{"b/b.go": "text"}`, "./...", "b/b.go"},
		{`{"b/new.go": "text"}`, "./...", "b/new.go"},
		{`{"b/asm.s": "asm"}`, "./...", "b/asm.s"},
		{`{"DIR/b/b.go": "DIR/text"}`, "./...", "b/b.go"},
		{`{"b/b.go": "text"}`, "./a", ""},
		{`{"b/b.go": ""}`, "./...", ""}, // go tells golyze that it is gone
		{`{}`, "./...", ""},
	} {
		text := `{"Replace": ` + strings.ReplaceAll(tc.overlay, "DIR", filepath.ToSlash(dir)) + `}`
		if err := os.WriteFile(filepath.Join(dir, "overlay.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Load(Options{Dir: dir, Patterns: []string{tc.pattern}, Env: append(os.Environ(), "GOFLAGS=-overlay=overlay.json")})
		switch {
		case tc.refused == "" && err != nil:
			t.Errorf("%s, %s: %v", tc.overlay, tc.pattern, err)
		case tc.refused != "" && (err == nil || !strings.Contains(err.Error(), "-overlay=overlay.json, which replaces "+filepath.Join(dir, tc.refused)+";")):
			t.Errorf("%s, %s: got %v, want an error that names %s", tc.overlay, tc.pattern, err, tc.refused)
		}
	}
}
