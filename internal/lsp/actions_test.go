package lsp

import (
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/golyze/golyze/internal/fix"
)

// editedText applies edits as an editor does, by the lines and the units of the
// encoding in the text before all of them.
func editedText(t *testing.T, before string, edits []textEdit, encoding string) string {
	t.Helper()
	offset := func(p position) int {
		at := 0
		for range p.Line {
			i := strings.IndexByte(before[at:], '\n')
			if i < 0 {
				t.Fatalf("no line %d in %q", p.Line, before)
			}
			at += i + 1
		}
		line, _, _ := strings.Cut(before[at:], "\n")
		units := utf16.Encode([]rune(line))
		count := len(units)
		if encoding == utf8Encoding {
			count = len(line)
		}
		if p.Character > count || p.Character == count && strings.HasSuffix(line, "\r") {
			t.Fatalf("character %d is past the line %q", p.Character, line)
		}
		if encoding == utf8Encoding {
			return at + p.Character
		}
		return at + len(string(utf16.Decode(units[:p.Character])))
	}
	out := before
	for _, e := range slices.Backward(edits) {
		out = out[:offset(e.Range.Start)] + e.NewText + out[offset(e.Range.End):]
	}
	return out
}

func TestTextEdits(t *testing.T) {
	for _, tc := range []struct {
		before, after string
		edits         []textEdit
	}{
		{"a\nb\n", "a\nb\n", []textEdit{}},
		{"a\n日𝒳 b c\nd\n", "a\n日𝒳 x c\nd\n", []textEdit{{textRange{position{1, 4}, position{1, 5}}, "x"}}},
		{"a\n𝒳\n", "a\n𝒴\n", []textEdit{{textRange{position{1, 0}, position{1, 2}}, "𝒴"}}},
		{"a\nb\nc\n", "a\nc\n", []textEdit{{textRange{position{1, 0}, position{2, 0}}, ""}}},
		{"a", "a\nb", []textEdit{{textRange{position{0, 1}, position{0, 1}}, "\nb"}}},
		{"", "a\n", []textEdit{{textRange{position{0, 0}, position{0, 0}}, "a\n"}}},
	} {
		if got := textEdits([]byte(tc.before), []byte(tc.after), utf16Encoding); !slices.Equal(got, tc.edits) {
			t.Errorf("%q to %q: %v, want %v", tc.before, tc.after, got, tc.edits)
		}
	}
	random := rand.New(rand.NewPCG(1, 2))
	parts := []string{"a", "b", "日", "本", "𝒳", "𝒴", "é", "\n", "\r\n", "\n"}
	text := func() string {
		var b strings.Builder
		for range random.IntN(12) {
			b.WriteString(parts[random.IntN(len(parts))])
		}
		return b.String()
	}
	for range 20000 {
		before, after := text(), text()
		for _, encoding := range []string{utf16Encoding, utf8Encoding} {
			if got := editedText(t, before, textEdits([]byte(before), []byte(after), encoding), encoding); got != after {
				t.Fatalf("%s: %q to %q gives %q", encoding, before, after, got)
			}
		}
	}
}

func TestEditOfADocument(t *testing.T) {
	version := 7
	s := &server{docs: map[string]document{"/m/a.go": {uri: "file:///m/a.go", version: &version, text: []byte("a\n")}}, uris: map[string]string{}}
	// The disk has a byte order mark, which editors leave out.
	change := changeOf(fix.File{Name: "/m/a.go", Before: []byte("\ufeffa\n"), After: []byte("\ufeffx\n")}, utf16Encoding)
	if want := []textEdit{{textRange{position{0, 0}, position{0, 1}}, "x"}}; !slices.Equal(change.edits, want) {
		t.Errorf("%v, want %v", change.edits, want)
	}
	edit, err := s.editOf([]textChange{change})
	if err != nil || len(edit.DocumentChanges) != 1 || *edit.DocumentChanges[0].TextDocument.Version != version {
		t.Errorf("%+v, %v", edit, err)
	}
	change.before = []byte("b\n")
	if edit, err := s.editOf([]textChange{change}); err != errOutdated {
		t.Errorf("%+v, %v for another text", edit, err)
	}
}

// While the fixes of a request are made, a directory becomes a link.
func TestAllowed(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mine, theirs := filepath.Join(top, "mine"), filepath.Join(top, "theirs")
	for _, dir := range []string{"mine/m/sub", "theirs/sub"} {
		if err := os.MkdirAll(filepath.Join(top, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range map[string]string{"mine/m/go.mod": "module m\n", "mine/m/.golyze.yaml": "rules: {}\n", "mine/m/a.go": "package m\n", "theirs/go.mod": "module m\n"} {
		if err := os.WriteFile(filepath.Join(top, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(mine, "m/sub/a.go")
	r := Request{Dir: filepath.Join(mine, "m")}
	if unchecked, _, _ := r.prepare([]string{mine}, map[string]document{file: {text: []byte("package sub\n")}}, nil); unchecked != "" || r.Edited[file] == nil {
		t.Fatalf("%q, edited %q", unchecked, r.Edited)
	}
	if err := r.Allowed(r.Edited); err != nil {
		t.Errorf("before the change: %v", err)
	}
	replace := func(dir, target string) {
		t.Helper()
		if err := errors.Join(os.Rename(dir, dir+".was"), os.Symlink(target, dir)); err != nil {
			t.Fatal(err)
		}
	}
	replace(filepath.Join(mine, "m/sub"), filepath.Join(theirs, "sub"))
	if r.Allowed(r.Edited) == nil || r.Allowed(nil) != nil {
		t.Error("the text below a link is allowed, or the module without it is not")
	}
	replace(filepath.Join(mine, "m"), theirs)
	if r.Allowed(nil) == nil {
		t.Error("a link that leads elsewhere is allowed")
	}
}
