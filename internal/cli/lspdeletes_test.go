package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The editor shows the comments that a fix deletes, and the log has the lines of
// golyze run --fix.
func TestLSPSaysWhichCommentsFixesDelete(t *testing.T) {
	const src = "package del\n\nimport \"sort\"\n\n// F sorts.\nfunc F(x []int) {\n\tsort.Slice(x, func(i, j int) bool {\n\t\t// ascending: the reader relies on it\n\t\treturn x[i] < x[j]\n\t})\n\tfor i := 0; i /* bound */ < 3; i++ {\n\t\tprintln(i)\n\t}\n\tfor i := 0; i /* two */ < 2; i++ {\n\t\tprintln(i)\n\t}\n\tfor i := 0; i /* one */ < 1; i++ {\n\t\tprintln(i)\n\t}\n}\n"
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  modernize/slicessort: error\n  modernize/rangeint: error\n  modernize/any: error\n",
		"del/a.go":     src,
		"del/b.go":     "package del\n\nfunc G(x interface{}) {}\n",
		// Its fix is left out, which only concerns this file.
		"c/c.go": "package c\n\nimport \"C\"\n\nvar v interface{}\n",
	})
	dir := workingDir(t)
	path := filepath.Join(dir, "del/a.go")
	e := startEditor(t, "", false, dir)
	e.opens(path, src)
	e.settle()

	lines := []string{
		"golyze: del/a.go:7: the fix of modernize/slicessort deletes the comment // ascending: the reader relies on it",
		"golyze: del/a.go:11: the fix of modernize/rangeint deletes the comment /* bound */",
		"golyze: del/a.go:14: the fix of modernize/rangeint deletes the comment /* two */",
		"golyze: del/a.go:17: the fix of modernize/rangeint deletes the comment /* one */",
	}
	if got := e.actions(path, fixAllKind); len(got) != 1 {
		t.Fatalf("%+v, messages %q, log %q", got, e.messages, e.logged)
	}
	want := strings.Join(lines[:3], "\n") + "\ngolyze: and 1 more, which the log of the language server names"
	if !slices.Equal(e.messages, []string{want}) {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
	if want := strings.Join(lines, "\n"); !slices.Contains(e.logged, want) {
		t.Errorf("log %q, want %q", e.logged, want)
	}

	// A quick fix says it once it is chosen.
	e.messages, e.logged = nil, nil
	i := slices.IndexFunc(e.actions(path), func(a editorAction) bool { return strings.HasPrefix(a.Title, "Fix modernize/slicessort") })
	if i < 0 || len(e.messages) > 0 {
		t.Fatalf("quick fix %d, messages %q", i, e.messages)
	}
	e.chooses(e.actions(path)[i])
	if !slices.Equal(e.messages, lines[:1]) || !slices.Contains(e.logged, lines[0]) {
		t.Errorf("messages %q, log %q, want %q", e.messages, e.logged, lines[0])
	}

	// Without a deleted comment there is no message.
	e.messages = nil
	other := filepath.Join(dir, "del/b.go")
	e.opens(other, "package del\n\nfunc G(x interface{}) {}\n")
	e.settle()
	if got := e.actions(other, fixAllKind); len(got) != 1 || len(e.messages) > 0 {
		t.Errorf("%+v, messages %q", got, e.messages)
	}
	e.quit()
}
