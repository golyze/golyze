package lsp

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDiagnosticRange(t *testing.T) {
	for _, tc := range []struct {
		line, encoding string
		column         int // in bytes, from 1
		start, end     int
	}{
		{"x := name1 + 2", utf16Encoding, 6, 5, 10},
		{"a += b", utf16Encoding, 3, 2, 3},
		{"/* 日𝒳 */ é2()", utf16Encoding, 15, 10, 12},
		{"/* 日𝒳 */ é2()", utf8Encoding, 15, 14, 17},
		{"\"𝒳\"", utf16Encoding, 2, 1, 3},
		{"short", utf16Encoding, 9, 5, 5},
		{"short", utf16Encoding, 0, 0, 5},
	} {
		got := diagnosticOf(Finding{Line: 3, Column: tc.column}, []byte(tc.line), tc.encoding).Range
		if want := (textRange{position{2, tc.start}, position{2, tc.end}}); got != want {
			t.Errorf("%q at %d in %s: got %v, want %v", tc.line, tc.column, tc.encoding, got, want)
		}
	}
}

func TestSplitLines(t *testing.T) {
	findings := []Finding{{Line: 2}, {Line: 9}, {Line: 0}}
	got := splitLines([]byte("a\r\nb\r\nc"), findings)
	for n, want := range map[int]string{0: "", 2: "b", 9: ""} {
		if string(got[n]) != want {
			t.Errorf("line %d: got %q, want %q", n, got[n], want)
		}
	}
}

func TestPathOf(t *testing.T) {
	for uri, want := range map[string]string{
		"file:///a%20b/%E6%97%A5.go":   "/a b/日.go",
		"file://localhost/a/../b.go":   "/b.go",
		"file://host/a.go":             "",
		"untitled:Untitled-1":          "",
		"git:/a.go?ref=HEAD":           "",
		"vscode-notebook-cell:/a.go#1": "",
		"file:a.go":                    "",
	} {
		if got := pathOf(uri); got != want {
			t.Errorf("%s: got %q, want %q", uri, got, want)
		}
	}
	for _, path := range []string{"/a b/日.go", "/a/%20#?.go"} {
		if got := pathOf(uriOf(path)); got != path {
			t.Errorf("%s: got %q back", path, got)
		}
	}
}

func TestChanges(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"", "one", "two/sub"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(top, dir, "go.mod"), []byte("module m\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	modules := []string{"", "one", "two/sub"}
	for path, want := range map[string][]string{
		"a.go":                           {""},
		"gone/a.go":                      {""},
		"one/pkg/a.go":                   {"one"},
		"one/pkg/a_amd64.s":              {"one"},
		"one/go.mod":                     {"", "one"},
		"two/.golyze.yaml":               {"", "two/sub"},
		"go.work":                        modules,
		".golyze/rules/r/rule.go":        modules,
		"one/.golyze/baseline/a.yaml":    {"", "one"},
		".golyze-fix-1/tmp/a.go":         nil,
		".golyze-fix-1/tmp/go.mod":       nil,
		"one/.golyze-fix-1/.golyze.yaml": nil,
		"README.md":                      nil,
	} {
		concerns := changes(filepath.Join(top, path), func(string, string) bool { return false })
		var got []string
		for _, m := range modules {
			if concerns(filepath.Join(top, m)) {
				got = append(got, m)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestReaders(t *testing.T) {
	top := t.TempDir()
	for name, text := range map[string]string{
		"app/go.mod":       "module m\n",
		"app/.golyze.yaml": "extends: [../shared/.golyze.yaml]\n",
		"app/pkg/a.go":     "package pkg\n",
		// A cycle, and a file that is missing.
		"shared/.golyze.yaml": "extends: [../base/b.yaml, ./.golyze.yaml, ./gone/c.yaml]\n",
		"base/b.yaml":         "rules: {}\n",
	} {
		path := filepath.Join(top, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("app", filepath.Join(top, "link")); err != nil {
		t.Fatal(err)
	}
	for _, module := range []string{"app", "link"} {
		reads := readers()
		for path, want := range map[string]bool{
			"app/.golyze.yaml":            true,
			"link/.golyze.yaml":           true,
			"shared/.golyze.yaml":         true,
			"shared/gone/c.yaml":          true,
			"base/b.yaml":                 true,
			"base/.golyze/rules/gone.go":  true,
			"base/other.yaml":             false,
			"shared/pkg/.golyze/rules.go": false,
		} {
			if got := reads(filepath.Join(top, module), filepath.Join(top, path)); got != want {
				t.Errorf("%s reads %s: got %v, want %v", module, path, got, want)
			}
		}
	}
}

func TestTrusts(t *testing.T) {
	top := t.TempDir()
	for _, dir := range []string{"mine/sub", "mine-not", "other"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, to := range map[string]string{"mine/out": "../other", "link": "mine"} {
		if err := os.Symlink(to, filepath.Join(top, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, trusted := range []string{"mine", "link"} {
		for dir, want := range map[string]bool{"mine": true, "mine/sub": true, "link/sub": true, "mine-not": false, "other": false, "mine/out": false, "": false, "mine/gone": false} {
			if _, got := trusts([]string{filepath.Join(top, trusted)}, filepath.Join(top, dir)); got != want {
				t.Errorf("%s with %s trusted: got %v, want %v", dir, trusted, got, want)
			}
		}
	}
}

func TestSameLines(t *testing.T) {
	for name, tc := range map[string]struct {
		before, after string
		want          []int
	}{
		"same":            {"a\nb", "a\nb", []int{0, 1}},
		"added above":     {"a\nb", "x\na\nb", []int{1, 2}},
		"changed":         {"a\nb\nc", "a\nx\nc", []int{0, -1, 2}},
		"removed":         {"a\nb\nc", "a\nc", []int{0, -1, 1}},
		"between edits":   {"p\n}\nf()\n}\nq", "P\n}\nf()\n}\nQ\n}", []int{-1, 1, 2, 3, -1}},
		"mark and CR":     {"\ufeffa\r\nb\r\n", "a\nb\n", []int{0, 1, 2}},
		"all of it gone":  {"a\nb", "c", []int{-1, -1}},
		"moved below one": {"a\nb\nc", "b\nc\na", []int{-1, 0, 1}},
	} {
		if got := sameLines([]byte(tc.before), []byte(tc.after)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestKeep(t *testing.T) {
	on := func(line int, code string) diagnostic {
		return diagnostic{Range: textRange{position{line, 0}, position{line, 1}}, Code: code}
	}
	was := shown{base: []byte("a\nb\nc"), diagnostics: []diagnostic{on(0, "r/a"), on(1, "r/b"), on(2, "golyze/c")}}
	now := shown{base: []byte("new\na\nB\nc"), diagnostics: []diagnostic{on(0, "r/new"), on(1, "r/other"), on(1, "golyze/d"), on(2, "r/e"), on(3, "golyze/c")}}
	want := []diagnostic{on(0, "r/new"), on(1, "r/a"), on(1, "golyze/d"), on(2, "r/e"), on(3, "golyze/c")}
	if got := keep(was, now); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// A module that is not trusted can have a link that never ends.
func TestDependencies(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.work": `go 1.27

replace example.org/x => ./c

use (
	./a
	./a/b
	./c
	./d
	./e
	./f
	./g
	./y
)
`,
		"a/go.mod":   "module example.com/a\n",
		"a/b/b.go":   "package b\n",
		"a/b/go.mod": "module example.com/a/b\n",
		"c/go.mod":   "module example.com/c\n",
		"c/c.go":     "package c\n\nimport _ \"example.com/a/b/x\"\n",
		// The longer path has no such package.
		"a/y/z/z.go": "package z\n",
		"y/go.mod":   "module example.com/a/y\n",
		"e/go.mod":   "module example.com/e\n",
		"e/e.go":     "package e\n\nimport _ \"example.com/a/y/z\"\n",
		// Replaced under another path.
		"f/go.mod": "module example.com/f\n\nrequire example.org/old v1.0.0\n\nreplace example.org/old v1.0.0 => ../c\n",
		"g/go.mod": "module example.com/g\n\nrequire example.org/x v1.0.0\n\nreplace example.org/x => ../e\n",
		"d/go.mod": "module example.com/d\n\nrequire example.com/c v0.0.0\n",
		// In no workspace, with a replace directive that no requirement uses.
		"h/go.mod": "module example.com/h\n\nrequire example.com/i v0.0.0\n\nreplace example.com/i => ../i\n\nreplace example.com/j => ../j\n\nreplace example.com/c => ../c\n",
		// The replace directive of a module that is not the main one does not count.
		"i/go.mod": "module example.com/i\n\nrequire example.com/j v0.0.0\n\nrequire example.com/d v0.0.0\n\nreplace example.com/d => ../d\n",
		"j/go.mod": "module example.com/j\n",
		// One directory for a version, and another one for the rest.
		"k/go.mod": "module example.com/k\n\nrequire example.org/two v1.0.0\n\nreplace example.org/two v1.0.0 => ../c\n\nreplace example.org/two => ../j\n",
		"l/go.mod": "module example.com/l\n\nrequire example.org/two v1.0.0\n\nrequire example.org/x v1.0.0\n\nreplace example.org/two => ../j\n\nreplace example.org/x v1.0.0 => ../c\n",
		"all.work": "go 1.27\n\nuse ./l\n\nreplace example.org/two v1.0.0 => ./i\n\nreplace example.org/x => ./e\n",
	} {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/dev/zero", filepath.Join(root, "c/zero.go")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", "")
	got := slices.Sorted(maps.Keys(dependencies(filepath.Join(root, "d"), nil, map[string][]string{})))
	if want := []string{filepath.Join(root, "a/b"), filepath.Join(root, "c")}; !slices.Equal(got, want) {
		t.Errorf("d depends on %q, want %q", got, want)
	}
	for module, want := range map[string]string{"e": "a", "f": "c a/b", "g": "c a/b", "h": ""} {
		var dirs []string
		for name := range strings.FieldsSeq(want) {
			dirs = append(dirs, filepath.Join(root, name))
		}
		slices.Sort(dirs)
		if got := slices.Sorted(maps.Keys(dependencies(filepath.Join(root, module), nil, map[string][]string{}))); !slices.Equal(got, dirs) {
			t.Errorf("%s depends on %q, want %q", module, got, dirs)
		}
	}
	// Unsaved text counts, and a module outside of the workspace has none.
	edited := map[string][]byte{filepath.Join(root, "a/a.go"): []byte("package a\n\nimport _ \"example.com/d\"\n")}
	if got := dependencies(filepath.Join(root, "a"), edited, map[string][]string{}); len(got) != 3 {
		t.Errorf("a depends on %v", got)
	}
	t.Setenv("GOWORK", "off")
	for module, want := range map[string][]string{
		"d": nil,
		"f": {filepath.Join(root, "c")},
		"h": {filepath.Join(root, "i"), filepath.Join(root, "j")},
		"k": {filepath.Join(root, "c"), filepath.Join(root, "j")},
	} {
		if got := slices.Sorted(maps.Keys(dependencies(filepath.Join(root, module), nil, map[string][]string{}))); !slices.Equal(got, want) {
			t.Errorf("without a workspace, %s depends on %v, want %v", module, got, want)
		}
	}
	// go.work wins over go.mod: for one version, or without a version for all.
	t.Setenv("GOWORK", filepath.Join(root, "all.work"))
	if got, want := slices.Sorted(maps.Keys(dependencies(filepath.Join(root, "l"), nil, map[string][]string{}))), []string{filepath.Join(root, "e"), filepath.Join(root, "i"), filepath.Join(root, "j")}; !slices.Equal(got, want) {
		t.Errorf("with replaces in go.work, l depends on %v, want %v", got, want)
	}
	// A module of the workspace takes one from outside of it.
	if err := os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.27\n\nuse ./h\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", "")
	if got := dependencies(filepath.Join(root, "h"), nil, map[string][]string{}); len(got) != 2 {
		t.Errorf("in a workspace, h depends on %v", got)
	}
}
