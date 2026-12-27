package cli

import (
	"encoding/json"
	"errors"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/lsp"
	"github.com/golyze/golyze/internal/report"
)

const fixAllKind = "source.fixAll.golyze"

type editorAction struct {
	Title, Kind string
	IsPreferred bool
	Edit        *struct {
		DocumentChanges []struct {
			TextDocument struct {
				URI     string
				Version *int
			}
			Edits []editorEdit
		}
	}
	raw json.RawMessage
}

type editorEdit struct {
	Range struct {
		Start, End struct{ Line, Character int }
	}
	NewText string
	Snippet *struct{ Kind, Value string }
}

var wholeFile = map[string]any{"start": map[string]any{"line": 0, "character": 0}, "end": map[string]any{"line": 1000, "character": 0}}

const ignoreTitle = "Add //golyze:ignore "

// actions asks for the fixes of the whole file.
func (e *editor) actions(path string, only ...string) []editorAction {
	e.t.Helper()
	return e.actionsAt(path, wholeFile, only...)
}

func (e *editor) actionsAt(path string, in map[string]any, only ...string) []editorAction {
	e.t.Helper()
	return slices.DeleteFunc(e.listed(path, in, only...), func(a editorAction) bool { return strings.HasPrefix(a.Title, ignoreTitle) })
}

// listed asks for the code actions of a range, also those that add a comment.
func (e *editor) listed(path string, in map[string]any, only ...string) []editorAction {
	e.t.Helper()
	about := map[string]any{"diagnostics": []any{}}
	if only != nil {
		about["only"] = only
	}
	m := e.request("textDocument/codeAction", map[string]any{"textDocument": map[string]any{"uri": uri(path)}, "range": in, "context": about})
	var raw []json.RawMessage
	if err := json.Unmarshal(m.Result, &raw); err != nil || raw == nil {
		e.t.Fatalf("code actions %s, %+v: %v", m.Result, m.Error, err)
	}
	out := make([]editorAction, len(raw))
	for i := range raw {
		out[i] = e.action(raw[i])
	}
	return out
}

func (e *editor) action(raw json.RawMessage) editorAction {
	e.t.Helper()
	a := editorAction{raw: raw}
	if err := json.Unmarshal(raw, &a); err != nil {
		e.t.Fatal(err)
	}
	return a
}

// chooses asks for the edit of a quick fix.
func (e *editor) chooses(a editorAction) editorAction {
	e.t.Helper()
	m := e.request("codeAction/resolve", a.raw)
	if m.Error != nil {
		e.t.Fatalf("%s: %s", a.Title, m.Error.Message)
	}
	return e.action(m.Result)
}

// with returns the text of a file after an action, which has to change that file
// alone and carry its version.
func (e *editor) with(a editorAction, path, text string) string {
	e.t.Helper()
	if a.Edit == nil || len(a.Edit.DocumentChanges) != 1 {
		e.t.Fatalf("%s has the edit %+v; messages %q", a.Title, a.Edit, e.messages)
	}
	change := a.Edit.DocumentChanges[0]
	if v := change.TextDocument.Version; change.TextDocument.URI != uri(path) || v == nil || *v != e.open[path] {
		e.t.Errorf("%s edits %+v, want version %d of %s", a.Title, change.TextDocument, e.open[path], path)
	}
	offset := func(line, character int) int {
		at := 0
		for range line {
			at += strings.IndexByte(text[at:], '\n') + 1
		}
		if e.utf8 {
			return at + character
		}
		rest, _, _ := strings.Cut(text[at:], "\n")
		return at + len(string(utf16.Decode(utf16.Encode([]rune(rest))[:character])))
	}
	out := text
	for _, edit := range slices.Backward(change.Edits) {
		if edit.Snippet != nil {
			edit.NewText = e.typed(*edit.Snippet)
		}
		out = out[:offset(edit.Range.Start.Line, edit.Range.Start.Character)] + edit.NewText + out[offset(edit.Range.End.Line, edit.Range.End.Character):]
	}
	return out
}

// fixedByRun is a file after golyze run with these flags on a saved copy.
func (e *editor) fixedByRun(dir string, unsaved map[string]string, file string, flags ...string) string {
	e.t.Helper()
	saved := savedCopy(e.t, dir, unsaved)
	cmd := exec.Command(e.cmd.Path, append([]string{"run", "--no-cache"}, flags...)...)
	cmd.Dir, cmd.Env = saved, append(cmd.Environ(), "TEST_AS_GOLYZE=1")
	out, _ := cmd.CombinedOutput()
	b, err := os.ReadFile(filepath.Join(saved, file))
	if err != nil {
		e.t.Fatalf("%v: %s", err, out)
	}
	return string(b)
}

// The findings of a file have different rules, so that golyze run can fix it alone.
var fixFiles = map[string]string{
	"go.mod": goMod,
	".golyze.yaml": "rules:\n  staticcheck/S1025: warning\n  modernize/any: error\n  modernize/slicescontains: error\n" +
		"  local/undefined: error\n",
	rulesFile: rulesOf(callsRule{Name: "undefined", Func: "println", Message: "Do not print; log.", Fix: "undefined"}),
	"a/a.go":  "package a\n\nimport \"fmt\"\n\n// One needs another import, and both leave the one of fmt.\nfunc A(names []string, n string) (string, bool) {\n\tfmt.Println(n)\n\t/* 日本語𝒳 */ s := fmt.Sprintf(\"%s\", n)\n\tfor _, name := range names {\n\t\tif name == s {\n\t\t\treturn s, true\n\t\t}\n\t}\n\treturn s, false\n}\n",
	// Without it, fmt is not used.
	"b/b.go": "package b\n\nimport \"fmt\"\n\nfunc B(x interface{}) string {\n\treturn /* é𝒳 */ fmt.Sprintf(\"%s\", \"b\")\n}\n",
}

func TestLSPFixesOneFinding(t *testing.T) {
	for _, utf8 := range []bool{false, true} {
		t.Run("utf8="+strconv.FormatBool(utf8), func(t *testing.T) {
			module(t, fixFiles)
			dir := workingDir(t)
			e := startEditor(t, "", utf8, dir)
			fixed := map[string]bool{}
			for _, file := range []string{"a/a.go", "b/b.go"} {
				path := filepath.Join(dir, file)
				// Unsaved, and above all findings.
				text := strings.Replace(fixFiles[file], "import", "// 𝒴.\n\nimport", 1)
				e.edits(path, text)
				e.settle()
				if got := e.actions(path); len(got) > 0 {
					t.Errorf("%d quick fixes before the check", len(got))
				}
				e.sees(path)
				e.settle()
				for _, a := range e.actions(path) {
					rule, _, _ := strings.Cut(strings.TrimPrefix(a.Title, "Fix "), ":")
					safe := strings.HasPrefix(rule, "modernize/")
					if a.Kind != "quickfix" || a.IsPreferred != safe || strings.HasSuffix(a.Title, " (suggestion)") == safe || a.Edit != nil {
						t.Errorf("%s", a.raw)
					}
					got := e.with(e.chooses(a), path, text)
					if want := e.fixedByRun(dir, map[string]string{path: text}, file, "--fix-suggestions", "--rules", rule); got != want || got == text {
						t.Errorf("%s gives\n%s\nand golyze run\n%s", a.Title, got, want)
					}
					saved := savedCopy(t, dir, map[string]string{path: got})
					build := exec.Command("go", "build", "./...")
					build.Dir = saved
					if out, err := build.CombinedOutput(); err != nil {
						t.Errorf("%s: %v: %s", a.Title, err, out)
					}
					fixed[file+" "+rule] = true
				}
			}
			if want := []string{"a/a.go modernize/slicescontains", "a/a.go staticcheck/S1025", "b/b.go modernize/any", "b/b.go staticcheck/S1025"}; !slices.Equal(keysOf(fixed), want) {
				t.Errorf("fixed %q, want %q", keysOf(fixed), want)
			}
			if len(e.messages) > 0 {
				t.Errorf("messages %q", e.messages)
			}
			e.quit()
		})
	}
}

func TestLSPFixesKeepLineEnds(t *testing.T) {
	const src = "package m\r\n\r\nvar  odd = 1\r\n\r\nfunc F(xs []int) bool {\r\n\tfor _, x := range xs {\r\n\t\tif x == 1 {\r\n\t\t\treturn true\r\n\t\t}\r\n\t}\r\n\treturn false\r\n}\r\n"
	const fixed = "package m\r\n\r\nimport \"slices\"\r\n\r\nvar  odd = 1\r\n\r\nfunc F(xs []int) bool {\r\n\treturn slices.Contains(xs, 1)\r\n}\r\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/slicescontains: error\n", "a.go": src})
	path := filepath.Join(workingDir(t), "a.go")
	e := startEditor(t, "", false, workingDir(t))
	e.opens(path, src)
	e.settle()
	for _, kind := range []string{"quickfix", fixAllKind} {
		got := e.actions(path, kind)
		if len(got) != 1 {
			t.Fatalf("%s: %+v, want one", kind, got)
		}
		if text := e.with(e.chooses(got[0]), path, src); text != fixed {
			t.Errorf("%s gives %q", kind, text)
		}
	}
	e.quit()
}

// Only the findings that the cursor touches, or that the editor names.
func TestLSPQuickFixAtTheCursor(t *testing.T) {
	module(t, fixFiles)
	path := filepath.Join(workingDir(t), "b/b.go")
	e := startEditor(t, "", false, workingDir(t))
	e.opens(path, fixFiles["b/b.go"])
	e.settle()
	at := func(line, character int) map[string]any {
		p := map[string]any{"line": line, "character": character}
		return map[string]any{"start": p, "end": p}
	}
	for text, rule := range map[string]string{"func": "", "interface": "modernize/any", "return": "", "Sprintf": "staticcheck/S1025"} {
		before, _, _ := strings.Cut(fixFiles["b/b.go"], text)
		line := before[strings.LastIndexByte(before, '\n')+1:]
		got := e.actionsAt(path, at(strings.Count(before, "\n"), len(utf16.Encode([]rune(line)))))
		if rule == "" && len(got) > 0 || rule != "" && (len(got) != 1 || !strings.HasPrefix(got[0].Title, "Fix "+rule+":")) {
			t.Errorf("at %s: %d quick fixes, want %q", text, len(got), rule)
		}
	}
	for _, only := range []string{"refactor", "source", "source.fixAll", "source.fixAll.eslint", "quickfix"} {
		got := e.actions(path, only)
		want := map[string]string{"source": fixAllKind, "source.fixAll": fixAllKind, "quickfix": "quickfix"}[only]
		if (len(got) == 0) != (want == "") || slices.ContainsFunc(got, func(a editorAction) bool { return a.Kind != want }) {
			t.Errorf("only %s: %+v, want %q", only, got, want)
		}
	}
	// Neovim 0.11 names those of the line, wherever the cursor is.
	named := []any{map[string]any{"code": 7, "message": map[string]any{"kind": "markdown", "value": "of another server"}}}
	for _, f := range e.files[path] {
		named = append(named, f)
	}
	m := e.request("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": uri(path)}, "range": at(0, 0),
		"context": map[string]any{"diagnostics": named},
	})
	if fixes, comments := strings.Count(string(m.Result), `"title":"Fix `), strings.Count(string(m.Result), `"title":"`+ignoreTitle); fixes != 2 || comments != 2 {
		t.Errorf("%d fixes and %d comments for the named findings, want 2 of each: %s", fixes, comments, m.Result)
	}
}

func TestLSPRefusesAFixThatBreaks(t *testing.T) {
	module(t, fixFiles)
	path := filepath.Join(workingDir(t), "a/a.go")
	e := startEditor(t, "", false, workingDir(t))
	text := "package a\n\nfunc A() {\n\tprintln(1)\n}\n"
	e.opens(path, "package a\n")
	e.saves(path, text)
	e.settle()
	got := e.actions(path)
	if len(got) != 1 {
		t.Fatalf("%+v", got)
	}
	if a := e.chooses(got[0]); a.Edit != nil {
		t.Errorf("the edit %+v", a.Edit)
	}
	want := "golyze did not apply the fix of local/undefined: example.com/m/a does not type-check with it: undefined: undefined"
	if len(e.messages) != 1 || e.messages[0] != want {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
	// Chosen in a menu that was open while the text changed.
	e.edits(path, text+"\n")
	if a := e.chooses(got[0]); a.Edit != nil || len(e.messages) != 2 || !strings.HasSuffix(e.messages[1], "the text changed since golyze checked it") {
		t.Errorf("the edit %+v, messages %q", a.Edit, e.messages)
	}
	if a := e.actions(path); len(a) > 0 {
		t.Errorf("%+v after an edit", a)
	}
	// The findings are for this text again.
	e.edits(path, text)
	if a := e.actions(path); len(a) != 1 {
		t.Errorf("%+v after the edit was undone", a)
	}
}

func TestLSPFixAll(t *testing.T) {
	module(t, map[string]string{
		"go.mod":       goMod,
		".golyze.yaml": "rules:\n  modernize/any: error\n  modernize/slicescontains: error\n  modernize/minmax: error\n  staticcheck/S1025: error\n  golyze/unused-suppression: error\n",
		"a.go":         "package m\n",
		"b.go":         "package m\n\nfunc other(x interface{}) {}\n",
	})
	dir := workingDir(t)
	path := filepath.Join(dir, "a.go")
	e := startEditor(t, "", false, dir)
	text := "package m\n\nimport \"fmt\"\n\nfunc F(names []string, x interface{}) (string, bool) {\n\n\tfmt.Println(/* 日𝒳 */ x)\n\tfor _, name := range names {\n\t\tif name == \"é\" {\n\t\t\tfmt.Println(name)\n\t\t\treturn fmt.Sprintf(\"%s\", \"1\"), true\n\t\t}\n\t}\n\treturn \"\", false\n}\n\nfunc G(names []string, name string) bool {\n\tfor _, n := range names {\n\t\tif n == name {\n\t\t\treturn true\n\t\t}\n\t}\n\treturn false\n}\n"
	e.edits(path, text)
	got := e.actions(path, fixAllKind)
	if len(got) != 1 || got[0].Kind != fixAllKind {
		t.Fatalf("%+v, messages %q, log %q", got, e.messages, e.logged)
	}
	fixed := e.with(got[0], path, text)
	if want := e.fixedByRun(dir, map[string]string{path: text}, "a.go", "--fix"); fixed != want {
		t.Errorf("source.fixAll.golyze gives\n%s\nand golyze run --fix\n%s", fixed, want)
	}
	if !strings.Contains(fixed, "x any") || !strings.Contains(fixed, "slices.Contains(") || !strings.Contains(fixed, "Sprintf") {
		t.Errorf("fixed\n%s", fixed)
	}
	e.saves(path, fixed)
	e.settle()
	if a := e.actions(path, fixAllKind); len(a) > 0 {
		t.Errorf("%+v is left", a)
	}
	for _, a := range e.actions(path) {
		if a.IsPreferred {
			t.Errorf("%s is left", a.Title)
		}
	}

	// A comment that suppresses nothing stays in unsaved text, where golyze removes
	// no rule ID.
	text = "package m\n\n//golyze:ignore modernize/minmax it is needed\nfunc F(x interface{}) {}\n"
	e.edits(path, text)
	if got := e.with(e.actions(path, fixAllKind)[0], path, text); got != strings.Replace(text, "interface{}", "any", 1) {
		t.Errorf("fixed\n%s", got)
	}

	// Nor is the comment to be removed one by one, once a check has read the text.
	e.sees(filepath.Join(dir, ".golyze.yaml"))
	e.settle()
	unused := func(f editorFinding) bool { return f.Code == "golyze/unused-suppression" }
	if !slices.ContainsFunc(e.files[path], unused) {
		t.Error("the comment is not taken for unused, so this test shows nothing")
	}
	if got := e.actions(path); len(got) != 1 || !strings.HasPrefix(got[0].Title, "Fix modernize/any:") {
		t.Errorf("%+v", got)
	}

	// A file that was never saved.
	path = filepath.Join(dir, "new.go")
	text = "package m\n\nfunc N(x interface{}) {}\n"
	e.opens(path, text)
	if got := e.with(e.actions(path, fixAllKind)[0], path, text); got != strings.Replace(text, "interface{}", "any", 1) {
		t.Errorf("fixed\n%s", got)
	}
	if len(e.messages) > 0 {
		t.Errorf("messages %q", e.messages)
	}
	e.quit()
}

// A kept finding is of an older text.
func TestLSPOffersNoFixForAKeptFinding(t *testing.T) {
	module(t, fixFiles)
	path := filepath.Join(workingDir(t), "b/b.go")
	e := startEditor(t, "", false, workingDir(t))
	e.opens(path, fixFiles["b/b.go"])
	e.settle()
	shown := len(e.files[path])
	if n := len(e.actions(path)); n != 2 || shown != 2 {
		t.Fatalf("%d quick fixes for %d findings", n, shown)
	}
	e.saves(path, fixFiles["b/b.go"]+"\nvar broken int = \"\"\n")
	e.settle()
	if n := len(e.actions(path)); n != 0 || len(e.files[path]) != shown {
		t.Errorf("%d quick fixes for %d kept findings", n, len(e.files[path]))
	}
}

// A check of two reads the unsaved text of one, but not that of three.
func TestLSPQuickFixesInAWorkspace(t *testing.T) {
	module(t, workspaceFiles)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	two := workspaceFiles["two/a.go"] + "\nfunc F(x interface{}) {}\n"
	put(t, map[string]string{".golyze.yaml": "rules:\n  modernize/any: error\n", "two/a.go": two})
	e := startEditor(t, "", false, dir)
	for _, name := range []string{"one/a.go", "two/a.go", "three/a.go"} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		e.opens(at(name), string(b))
	}
	e.settle()
	for _, tc := range []struct {
		edited, text string
		want         int
	}{
		{"three/a.go", "package three\n", 1},
		{"one/a.go", "package one\n\nfunc A() {}\n", 0},
		{"one/a.go", workspaceFiles["one/a.go"], 1},
		{"one/b.go", "package one\n\nvar B int\n", 0},
	} {
		e.edits(at(tc.edited), tc.text)
		if got := e.actions(at("two/a.go")); len(got) != tc.want {
			t.Errorf("%d quick fixes with %q in %s, want %d", len(got), tc.text, tc.edited, tc.want)
		}
		// Opening a file starts a check, and so does an edit back to the disk.
		e.settle()
	}
}

// Fixing type-checks code, so it needs the same trust as a check.
func TestLSPFixTrust(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	mine, theirs := filepath.Join(dir, "mine"), filepath.Join(dir, "theirs")
	const text = "package m\n\nfunc F(x interface{}) {}\n"
	for _, name := range []string{"mine/m", "theirs"} {
		put(t, map[string]string{name + "/go.mod": goMod, name + "/.golyze.yaml": "rules:\n  modernize/any: error\n", name + "/a.go": text})
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"bin/go": "#!/bin/sh\ntouch " + dir + "/ran\nexec " + goTool + " \"$@\"\n"})
	if err := os.Chmod("bin/go", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	e := startEditor(t, "", false, mine)
	wantNone := func(path string) {
		t.Helper()
		_ = os.Remove("ran")
		line := len(e.logged)
		if got := e.actions(path, fixAllKind, "quickfix"); len(got) > 0 {
			t.Errorf("%+v in %s", got, path)
		}
		if _, err := os.Stat("ran"); err == nil {
			t.Error("the go command ran")
		}
		if out, err := exec.Command("pgrep", "-P", strconv.Itoa(e.cmd.Process.Pid)).Output(); err == nil {
			t.Errorf("processes %s", out)
		}
		if got := e.checkedSince(line); len(got) > 0 {
			t.Errorf("checked %q", got)
		}
	}
	e.opens(filepath.Join(theirs, "a.go"), text)
	wantNone(filepath.Join(theirs, "a.go"))

	path := filepath.Join(mine, "m/a.go")
	e.opens(path, text)
	e.settle()
	chosen := e.actions(path)
	if _, err := os.Stat("ran"); err != nil || len(chosen) != 1 || len(e.actions(path, fixAllKind)) != 1 {
		t.Fatalf("%+v in a trusted module: %v", chosen, err)
	}
	// Now the directory leads elsewhere.
	if err := os.Rename("mine/m", "was"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(theirs, "mine/m"); err != nil {
		t.Fatal(err)
	}
	if got := e.actions(path, fixAllKind); len(got) > 0 {
		t.Errorf("%+v by a link", got)
	}
	_ = os.Remove("ran")
	if a := e.chooses(chosen[0]); a.Edit != nil || !strings.HasSuffix(e.messages[len(e.messages)-1], "it is in none of the trusted directories any more") {
		t.Errorf("the edit %+v, messages %q", a.Edit, e.messages)
	}
	if _, err := os.Stat("ran"); err == nil {
		t.Error("the go command ran by a link")
	}
}

func TestLSPRefusesAFixBelowALink(t *testing.T) {
	module(t, fixFiles)
	path := filepath.Join(workingDir(t), "b/b.go")
	e := startEditor(t, "", false, workingDir(t))
	e.opens(path, fixFiles["b/b.go"])
	e.settle()
	chosen := e.actions(path)
	put(t, map[string]string{"other/b.go": "package b\n"})
	if err := errors.Join(os.Rename("b", "was"), os.Symlink("other", "b")); err != nil {
		t.Fatal(err)
	}
	if a := e.chooses(chosen[0]); a.Edit != nil || len(e.messages) != 1 || !strings.HasSuffix(e.messages[0], ": its directory is a link now, which golyze does not follow") {
		t.Errorf("the edit %+v, messages %q", a.Edit, e.messages)
	}
}

// The editor's text was on disk when golyze offered to remove the ID.
func TestLSPKeepsAnIDOfUnsavedText(t *testing.T) {
	is := report.Issue{Rule: linters.UnusedSuppression, Pos: token.Position{Filename: "/m/a.go", Line: 1, Column: 1}}
	is.SetFix(&report.Fix{Safe: true, Edits: []report.Edit{{File: "/m/a.go"}}})
	finding := findingOf(is)
	r := lsp.FixRequest{Request: lsp.Request{Edited: map[string][]byte{"/m/a.go": []byte("package m\n")}}, File: "/m/a.go", Finding: &finding}
	res, err := fixForEditor(r, func(map[string][]byte) (*passResult, error) {
		return &passResult{Issues: []report.Issue{is}}, nil
	})
	if err != nil || len(res.Files) > 0 || !strings.Contains(res.Refused, "save the file first") {
		t.Errorf("%+v, %v", res, err)
	}
}

// Each lint of a fix asks again whether it may start.
func TestLSPAsksBeforeEachStart(t *testing.T) {
	refused := errors.New("not here")
	_, err := checkForEditor(t.Context(), lsp.Request{Dir: "/nowhere", Allowed: func(map[string][]byte) error { return refused }}, true)
	if !errors.Is(err, refused) {
		t.Errorf("%v, want %v", err, refused)
	}
}

// An editor that no longer waits, or that has another text, ends what runs.
func TestLSPEndsAFix(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/any: error\n", "a.go": "package m\n\n// int f(void) { return 1; }\nimport \"C\"\n\nfunc F() { C.f() }\n"})
	dir := workingDir(t)
	path := filepath.Join(dir, "b.go")
	put(t, map[string]string{"cc.sh": hangingCC(dir, "[ -e "+dir+"/hang ] && "), "b.go": "package m\n"})
	if err := os.Chmod("cc.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", filepath.Join(dir, "cc.sh"))
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("GOLYZE_CACHE", filepath.Join(t.TempDir(), "cache"))
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	e := startEditor(t, "", false, dir)
	e.opens(path, "package m\n")
	e.settle()
	for i, end := range []struct {
		name string
		do   func(id int)
		want string
	}{
		{"cancelled", func(id int) { e.notify("$/cancelRequest", map[string]any{"id": id}) }, "the request was cancelled"},
		{"edited", func(int) { e.edits(path, "package m\n\nvar Edited int\n") }, "the text changed since golyze checked it"},
		{"shut down", func(int) { e.notify("shutdown", nil) }, "the request was cancelled"},
	} {
		// Another text, so that cgo runs again.
		put(t, map[string]string{"hang": "", "a.go": "package m\n\n// int f(void) { return " + strconv.Itoa(i+2) + "; }\nimport \"C\"\n\nfunc F() { C.f() }\n"})
		_ = os.Remove("pids")
		e.id++
		id := e.id
		e.send(map[string]any{"id": id, "method": "textDocument/codeAction", "params": map[string]any{
			"textDocument": map[string]any{"uri": uri(path)}, "range": map[string]any{}, "context": map[string]any{"only": []string{fixAllKind}},
		}})
		for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
			if b, _ := os.ReadFile("pids"); len(b) > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the C compiler did not run", end.name)
			}
		}
		end.do(id)
		m := e.receive()
		for string(m.ID) != strconv.Itoa(id) || m.Method != "" {
			m = e.receive()
		}
		if m.Error == nil || m.Error.Message != end.want {
			t.Errorf("%s: %s, %+v, want the error %q", end.name, m.Result, m.Error, end.want)
		}
		wantGoneAll(t)
	}
}

// wantGoneAll waits for the C compilers of hangingCC.
func wantGoneAll(t *testing.T) {
	t.Helper()
	b, err := os.ReadFile("pids")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.FieldsSeq(string(b)) {
		pid, err := strconv.Atoi(line)
		if err != nil {
			t.Fatal(err)
		}
		wantGone(t, pid)
	}
}
