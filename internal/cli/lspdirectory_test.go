package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
)

func TestLSPDirectoryInAnotherLetterCase(t *testing.T) {
	testDirectorySpelled(t, "Work", "work")
}

// VS Code names a file by composed letters on macOS, whatever the disk has.
func TestLSPDirectoryInAnotherUnicodeForm(t *testing.T) {
	t.Run("composed", func(t *testing.T) { testDirectorySpelled(t, "cafe\u0301", "caf\u00e9") })
	t.Run("decomposed", func(t *testing.T) { testDirectorySpelled(t, "caf\u00e9", "cafe\u0301") })
}

// testDirectorySpelled opens two modules below a directory that the disk lists as
// one name and the client knows by another.
func testDirectorySpelled(t *testing.T, listed, opened string) {
	const (
		one        = "package one\n\nfunc A() {}\n"
		deprecated = "package one\n\n// A is.\n//\n// Deprecated: do not.\nfunc A() {}\n"
		two        = "package two\n\nimport \"example.com/one\"\n\nfunc b() { one.A() }\n"
		// The disk has no interface{}.
		unsaved = two + "\nvar V interface{}\n"
	)
	module(t, map[string]string{
		listed + "/shared.yaml":      "rules:\n  modernize/any: error\n  staticcheck/SA1019: error\n",
		listed + "/one/.golyze.yaml": "extends: [../shared.yaml]\n",
		listed + "/one/go.mod":       "module example.com/one\n\ngo 1.27\n",
		listed + "/one/a.go":         one,
		listed + "/two/.golyze.yaml": "extends: [../shared.yaml]\n",
		listed + "/two/go.mod":       "module example.com/two\n\ngo 1.27\n\nrequire example.com/one v0.0.0\n\nreplace example.com/one => ../one\n",
		listed + "/two/b.go":         two,
	})
	lettercasetest.Need(t, opened)
	onDisk, dir := filepath.Join(workingDir(t), listed), filepath.Join(workingDir(t), opened)
	a, b := filepath.Join(dir, "one/a.go"), filepath.Join(dir, "two/b.go")

	e := startEditor(t, "", false, dir)
	e.opens(a, deprecated)
	e.opens(b, unsaved)
	e.settle()
	wantRules := func(want ...string) {
		t.Helper()
		var got []string
		for _, f := range e.files[b] {
			got = append(got, f.Code)
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("rules %q, want %q; all: %q; messages %q", got, want, e.shows(), e.messages)
		}
	}
	wantRules("modernize/any", "staticcheck/SA1019")
	fixed := strings.Replace(unsaved, "interface{}", "any", 1)
	for _, kind := range []string{"quickfix", fixAllKind} {
		got := e.actions(b, kind)
		if len(got) != 1 {
			t.Fatalf("%s: %+v, want one; messages %q", kind, got, e.messages)
		}
		if text := e.with(e.chooses(got[0]), b, unsaved); text != fixed {
			t.Errorf("%s gives %q", kind, text)
		}
	}
	ignore, ok := e.ignores(b, "staticcheck/SA1019")[5]
	if !ok {
		t.Fatalf("no comment is offered; messages %q", e.messages)
	}
	ignored := e.with(e.chooses(ignore), b, unsaved)
	if !strings.Contains(ignored, "{ one.A() } //golyze:ignore staticcheck/SA1019\n") {
		t.Errorf("the comment gives %q", ignored)
	}
	e.saves(b, ignored)
	e.settle()
	wantRules("modernize/any")

	put(t, map[string]string{listed + "/shared.yaml": "rules:\n  modernize/any: off\n"})
	e.sees(filepath.Join(dir, "shared.yaml"))
	e.settle()
	wantRules()
	put(t, map[string]string{listed + "/shared.yaml": "rules:\n  modernize/any: error\n", listed + "/two/c.go": "package two\n\nvar W interface{}\n"})
	e.sees(filepath.Join(dir, "shared.yaml"), filepath.Join(dir, "two/c.go"))
	e.settle()
	wantRules("modernize/any")
	wantAt(t, e, filepath.Join(dir, "two/c.go"), 3)
	for path := range e.sent {
		if strings.HasPrefix(path, onDisk+"/") {
			t.Errorf("findings were sent for %s, which the client does not know", path)
		}
	}
	e.quit()

	// The one name makes the other no trusted one.
	for trusted, file := range map[string]string{onDisk: b, dir: filepath.Join(onDisk, "two/b.go")} {
		e := startEditor(t, "", false, trusted)
		e.opens(file, unsaved)
		e.settle()
		if len(e.shows()) > 0 || len(e.messages) != 1 || !strings.Contains(e.messages[0], "golyze does not check") {
			t.Errorf("with %s trusted, %s shows %q, messages %q", trusted, file, e.shows(), e.messages)
		}
		e.quit()
	}
}
