package changed

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// FuzzReplacePaths expects other paths to change nothing else in a module or workspace
// file, and to move no line of it.
func FuzzReplacePaths(f *testing.F) {
	for _, s := range []string{
		"module m\n\ngo 1.25\n\ntoolchain go1.25.1\n\ngodebug (\n\tdefault=go1.21\n)\n\ntool x.y/z\n\nignore ./node_modules\n\nrequire (\n\tx.y/z v1.0.0 // indirect\n)\n\nexclude x.y/z v1.0.1\n\nretract [v1.0.0, v1.1.0] // why\n\nreplace (\n\tx.y/a v1.0.0 => \"/a b\" // c\n\n\tx.y/b => /a/b\n\tx.y/c => x.y/d v1.0.0\n)\n",
		"module m\r\nreplace x.y/a => /a/b // c\r\nreplace\tx.y/b  v1.0.0  =>  `/b`\r\n",
		"module m\nreplace \"x.y/a\" => /a", "// c\n/* d */\nmodule m\nreplace x.y/a => /a/a/a//\n",
		"\ufeffmodule m\nreplace x.y/a => /a\n",
		"go 1.25\n\nuse /a\nuse (\n\t\"/b c\" // x\n\t./d\n)\nreplace x.y/a => /e\n",
	} {
		f.Add([]byte(s), "./é x")
		f.Add([]byte(s), "../y")
	}
	f.Fuzz(func(t *testing.T, data []byte, to string) {
		if !modfile.IsDirectoryPath(to) || strings.ContainsAny(to, "\x00\n\r\\\ufffd") || strings.TrimSpace(to) != to {
			return
		}
		for _, file := range []string{"go.mod", "go.work"} {
			paths := pathsOf(file, data)
			was := map[string]bool{}
			for i, p := range paths {
				if strings.HasPrefix(p.path, "/") {
					paths[i].to = to
					was[p.path] = true
				}
			}
			if len(was) == 0 {
				continue
			}
			out := replacePaths(data, paths)
			if a, b := bytes.Count(data, []byte("\n")), bytes.Count(out, []byte("\n")); a != b {
				t.Errorf("%q to %q: %d lines, had %d", data, out, b, a)
			}
			want := spelled(t, file, data, func(p string) string {
				if was[p] {
					return to
				}
				return p
			})
			if got := spelled(t, file, out, func(p string) string { return p }); got != want {
				t.Errorf("%q to %q: says\n%s\nwant\n%s", data, out, got, want)
			}
		}
	})
}

// spelled is what the directives of a file say, with other directories.
func spelled(t *testing.T, file string, data []byte, dir func(string) string) string {
	var b strings.Builder
	replaces := func(in []*modfile.Replace) {
		for _, r := range in {
			if r.New.Version == "" {
				r.New.Path = dir(r.New.Path)
			}
			fmt.Fprintln(&b, "replace", r.Old, r.New, comments(r.Syntax))
		}
	}
	if file == "go.work" {
		w, err := modfile.ParseWork(file, data, nil)
		if err != nil {
			t.Fatalf("%q: %v", data, err)
		}
		for _, u := range w.Use {
			fmt.Fprintln(&b, "use", dir(u.Path), comments(u.Syntax))
		}
		replaces(w.Replace)
		return b.String()
	}
	m, err := modfile.Parse(file, data, nil)
	if err != nil {
		t.Fatalf("%q: %v", data, err)
	}
	for _, r := range m.Require {
		fmt.Fprintln(&b, "require", r.Mod, r.Indirect)
	}
	for _, r := range m.Exclude {
		fmt.Fprintln(&b, "exclude", r.Mod)
	}
	for _, r := range m.Retract {
		fmt.Fprintln(&b, "retract", r.VersionInterval, r.Rationale)
	}
	for _, r := range m.Tool {
		fmt.Fprintln(&b, "tool", r.Path)
	}
	replaces(m.Replace)
	return b.String()
}

func comments(l *modfile.Line) string {
	var out []string
	for _, c := range append(append(l.Before, l.Suffix...), l.After...) {
		out = append(out, c.Token)
	}
	return strings.Join(out, "|")
}

// FuzzOldLines expects a line to have the text of the one that it was before, unless it
// was edited in place, and the lines to stay in order.
func FuzzOldLines(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nx\nc\n")
	f.Add("a\nb\nc", "b\nc\n")
	f.Add("--- a\n+++ b\n@@ -1 +1 @@\n", "+++ b\n@@ -1 +1 @@\n--- a\n")
	f.Add("a\n\\ No newline at end of file", "\\ No newline at end of file\n- a\n")
	f.Fuzz(func(t *testing.T, before, after string) {
		old, now := strings.Split(before, "\n"), strings.Split(after, "\n")
		lines := oldLines([]byte(before), []byte(after))
		if len(lines) != len(now) {
			t.Fatalf("%d lines, want %d", len(lines), len(now))
		}
		last := 0
		for i, l := range lines {
			if l == 0 || i == len(now)-1 && now[i] == "" {
				continue // added, or the end of the file
			}
			if l <= last || l > len(old) {
				t.Fatalf("line %d was line %d, and one above it line %d", i+1, l, last)
			}
			last = l
		}
		// What both start and end with was not edited.
		for i := 0; i < min(len(old), len(now))-1 && old[i] == now[i]; i++ {
			if lines[i] != i+1 {
				t.Fatalf("line %d was line %d", i+1, lines[i])
			}
		}
	})
}
