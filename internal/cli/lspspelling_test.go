package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const spellingSrc = "package pkg\n\nvar V interface{}\n"

// The two Unicode forms of café.go.
const (
	composed   = "caf\u00e9.go"
	decomposed = "cafe\u0301.go"
)

func spellingModule(t *testing.T, name string) {
	t.Helper()
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/any: error\n", "pkg/" + name: spellingSrc})
}

// Where the form of a name does not count, an editor can open a file by another
// one than the disk has.
func TestLSPOtherUnicodeForm(t *testing.T) {
	for _, names := range [][2]string{{decomposed, composed}, {composed, decomposed}} {
		t.Run(names[0], func(t *testing.T) {
			spellingModule(t, names[0])
			if _, err := os.Stat("pkg/" + names[1]); err != nil {
				t.Skip("the form of a name counts here")
			}
			dir := workingDir(t)
			e := startEditor(t, "", false, dir)
			path := filepath.Join(dir, "pkg", names[1])
			unsaved := "// Unsaved.\n" + spellingSrc
			e.opens(path, unsaved)
			e.settle()
			wantAt(t, e, path, 4)
			for _, kind := range []string{"quickfix", fixAllKind} {
				got := e.actions(path, kind)
				if len(got) != 1 {
					t.Fatalf("%s: %+v, want one; messages %q", kind, got, e.messages)
				}
				if text := e.with(e.chooses(got[0]), path, unsaved); text != "// Unsaved.\npackage pkg\n\nvar V any\n" {
					t.Errorf("%s gives %q", kind, text)
				}
			}
			e.quit()
		})
	}
}

// A rename that changes only how a name is spelled leaves the file open under
// the old one in VS Code, which saves it there.
func TestLSPRenamedWhileOpen(t *testing.T) {
	for _, tc := range []struct {
		name, from, to string
		watches        bool
	}{
		{"upper", "a.go", "A.go", true},
		{"lower", "A.go", "a.go", true},
		{"saved only", "a.go", "A.go", false},
		{"composed", decomposed, composed, true},
		{"decomposed", composed, decomposed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spellingModule(t, tc.from)
			if _, err := os.Stat("pkg/" + tc.to); err != nil {
				t.Skip("this spelling counts here")
			}
			dir := workingDir(t)
			e := startEditor(t, "", false, dir)
			path, renamed := filepath.Join(dir, "pkg", tc.from), filepath.Join(dir, "pkg", tc.to)
			e.opens(path, spellingSrc)
			e.settle()
			wantAt(t, e, path, 3)
			if err := os.Rename(path, renamed); err != nil {
				t.Fatal(err)
			}
			if tc.watches {
				e.sees(path, renamed)
				e.settle()
				wantAt(t, e, path, 3)
			}
			saved := "// Saved.\n" + spellingSrc
			e.saves(path, saved)
			e.settle()
			wantAt(t, e, path, 4)
			for _, kind := range []string{"quickfix", fixAllKind} {
				got := e.actions(path, kind)
				if len(got) != 1 {
					t.Fatalf("%s: %+v, want one; messages %q", kind, got, e.messages)
				}
				if text := e.with(e.chooses(got[0]), path, saved); text != "// Saved.\npackage pkg\n\nvar V any\n" {
					t.Errorf("%s gives %q", kind, text)
				}
			}
			// Unsaved text is checked under the name that the disk has now.
			e.edits(path, "// Unsaved.\n"+saved)
			e.saves(filepath.Join(dir, "other.go"), "package m\n")
			e.settle()
			wantAt(t, e, path, 5)
			// Also an empty list would replace the findings in an editor that
			// takes the two names for one file.
			if n := e.sent[renamed]; n > 0 {
				t.Errorf("%d lists were sent for %s, which is not open", n, renamed)
			}
			e.quit()
		})
	}
}

// wantAt fails unless the editor has one finding, on this line of path.
func wantAt(t *testing.T, e *editor, path string, line int) {
	t.Helper()
	var got []int
	for _, f := range e.files[path] {
		got = append(got, f.Range.Start.Line+1)
	}
	if !slices.Equal(got, []int{line}) {
		t.Errorf("findings of %s on lines %v, want %d; all: %q", path, got, line, e.shows())
	}
}
