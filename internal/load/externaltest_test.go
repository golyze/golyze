package load

import (
	"os"
	"path/filepath"
	"testing"
)

// The name comes from the text that the listing was made of, such as an
// unsaved file in an editor, and not from the file on disk.
func TestNameExternalTestsReadsEditedText(t *testing.T) {
	dir := t.TempDir()
	saved, unsaved := filepath.Join(dir, "a.go"), filepath.Join(dir, "unsaved")
	for name, text := range map[string]string{saved: "package a\n", unsaved: "package c\n"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := build([]*listed{
		{ImportPath: "w/a", Name: "c", GoFiles: []string{saved}, InvalidGoFiles: []string{filepath.Join(dir, "a_test.go")}},
		{ImportPath: "w/a_test [w/a.test]", Name: "c_test", ForTest: "w/a"},
	}, true, map[string]string{saved: unsaved})
	if got := g.ByID["w/a_test [w/a.test]"].Name; got != "c_test" {
		t.Errorf("name %q, want c_test", got)
	}
}
