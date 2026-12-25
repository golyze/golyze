package lsp

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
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
		"a.go":                          {""},
		"gone/a.go":                     {""},
		"one/pkg/a.go":                  {"one"},
		"one/go.mod":                    {"", "one"},
		"two/golyze.yaml":               {"", "two/sub"},
		"go.work":                       modules,
		".golyze/rules/r/rule.go":       modules,
		"one/.golyze/baseline/a.yaml":   {"", "one"},
		".golyze-fix-1/tmp/a.go":        nil,
		".golyze-fix-1/tmp/go.mod":      nil,
		"one/.golyze-fix-1/golyze.yaml": nil,
		"README.md":                     nil,
	} {
		concerns := changes(filepath.Join(top, path))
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
