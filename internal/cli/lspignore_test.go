package cli

import (
	"go/format"
	"maps"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const reason = "it costs $5 {here}"

// typed is the text of a snippet after the reason was typed where the cursor is.
func (e *editor) typed(s struct{ Kind, Value string }) string {
	e.t.Helper()
	before, after, found := strings.Cut(s.Value, "$0")
	if s.Kind != "snippet" || !found {
		e.t.Fatalf("the snippet %+v", s)
	}
	unescaped := strings.NewReplacer(`\\`, `\`, `\$`, "$", `\}`, "}")
	return unescaped.Replace(before) + reason + unescaped.Replace(after)
}

// ignores returns the actions that add a comment for a rule, by line.
func (e *editor) ignores(path, rule string) map[int]editorAction {
	e.t.Helper()
	out := map[int]editorAction{}
	for _, f := range e.files[path] {
		if f.Code != rule {
			continue
		}
		cursor := map[string]any{"line": f.Range.Start.Line, "character": f.Range.Start.Character}
		for _, a := range e.listed(path, map[string]any{"start": cursor, "end": cursor}) {
			if a.Title == ignoreTitle+rule {
				out[f.Range.Start.Line+1] = a
			}
		}
	}
	return out
}

// found are the findings of golyze run on a saved copy, without their lines.
func (e *editor) found(dir string, unsaved map[string]string) []string {
	e.t.Helper()
	out := e.runsOn(dir, unsaved)
	for i := range out {
		out[i] = regexp.MustCompile(`:\d+:\d+:`).ReplaceAllString(out[i], ":")
		// golyze/foreign-suppression names the rules that still report something.
		out[i] = regexp.MustCompile(`write //golyze:ignore \S+ <reason>, and remove this comment`).ReplaceAllString(out[i], "this run has no error or warning that it is for; remove it")
	}
	slices.Sort(out)
	return out
}

const ignoreConfig = "rules:\n  staticcheck/S1025: error\n  staticcheck/ST1000: error\n  staticcheck/ST1003: error\n  staticcheck/ST1020: error\n  modernize/any: error\n" +
	"  govet/buildtag: error\n  govet/asmdecl: error\n  golyze/foreign-suppression: error\n  golyze/suppression-reason: error\n  golyze/unused-suppression: error\n"

func TestLSPAddsAComment(t *testing.T) {
	type place struct {
		rule string
		line int
		src  string
		// want is what the file has with the comment, which is COMMENT here.
		want string
	}
	const doc = "// Package p is a test.\n"
	places := map[string]place{
		"statement": {"staticcheck/S1025", 8, doc + "package p\n\nimport \"fmt\"\n\n// F is one.\nfunc F(s string) {\n\tfmt.Println(fmt.Sprintf(\"%s\", s))\n\tfmt.Println(fmt.Sprintf(\"%s\", s))\n}\n",
			"\tfmt.Println(fmt.Sprintf(\"%s\", s)) COMMENT\n\tfmt.Println(fmt.Sprintf(\"%s\", s))\n"},
		"commented": {"modernize/any", 5, doc + "package p\n\nfunc f() {\n\tvar x interface{} // of all\n\tvar y interface{}\n\t_, _ = x, y\n}\n",
			"\tCOMMENT\n\tvar x interface{} // of all\n"},
		"ignored": {"modernize/any", 4, doc + "package p\n\nvar userId interface{} //golyze:ignore staticcheck/ST1003 as in the API\n",
			"\nCOMMENT\nvar userId interface{} //golyze:ignore staticcheck/ST1003 as in the API\n"},
		"nolint": {"modernize/any", 6, doc + "package p\n\nfunc f() {\n\t//nolint:all\n\tvar x interface{} // of all\n\t_ = x\n}\n",
			"\tCOMMENT\n\t//nolint:all\n\tvar x"},
		"str": {"modernize/any", 5, doc + "package p\n\nfunc f() {\n\tx := []string{interface{}(`a\nb`).(string), `c`}\n\t_ = x\n}\n",
			"\tCOMMENT\n\tx := []string{interface{}(`a\n"},
		"clause": {"modernize/any", 6, doc + "package p\n\nfunc f(x error) {\n\tswitch x.(type) {\n\tcase interface{}: // all\n\t\tvar y interface{}\n\t\t_ = y\n\t}\n}\n",
			"COMMENT\n\tcase interface{}: // all\n"},
		// gofmt moves the comments of the other fields.
		"field": {"modernize/any", 6, doc + "package p\n\ntype t struct {\n\ta      int // one\n\tlonger interface{}\n\tc      int // three\n}\n",
			"interface{} COMMENT\n"},
		// gofmt sets a directive apart from the text.
		"docs": {"staticcheck/ST1020", 4, doc + "package p\n\n// Does it,\n// and more.\nfunc F(x interface{}) {}\n",
			"// Does it,\n// and more.\n//\nCOMMENT\nfunc F(x interface{}) {}\n"},
		"clausefirst": {"staticcheck/ST1000", 1, "package p\n\nvar x interface{}\n", "package p COMMENT\n"},
		"twice":       {"modernize/any", 4, doc + "package p\n\nvar x, y = interface{}(1), interface{}(2)\n", "interface{}(2) COMMENT\n"},
		"unicode":     {"modernize/any", 4, doc + "package p\n\nvar x, y = \"日本語𝒳\", interface{}(\"é\")\n", "interface{}(\"é\") COMMENT\n"},
		"crlf": {"modernize/any", 5, strings.ReplaceAll(doc+"package p\n\nvar (\n\tx interface{} // of all\n\ty interface{}\n)\n", "\n", "\r\n"),
			"(\r\n\tCOMMENT\r\n\tx "},
		"foreign": {"golyze/foreign-suppression", 4, doc + "package p\n\nvar x interface{} //nolint:gochecknoglobals // needed\n",
			"\nCOMMENT\nvar x"},
		"unformatted": {"modernize/any", 5, doc + "package p\n\nfunc f() {\n  var  x interface{} // of all\n  _ = x\n}\n",
			"{\n  COMMENT\n  var  x interface{} // of all\n"},
	}
	files := map[string]string{"go.mod": goMod, ".golyze.yaml": ignoreConfig}
	for name, p := range places {
		files[name+"/a.go"] = p.src
	}
	module(t, files)
	dir := workingDir(t)

	for _, snippets := range []bool{false, true} {
		e := startEditorWith(t, "", snippets, map[string]any{"snippetEditSupport": snippets}, dir)
		var before []string
		saved := map[string]string{}
		var gone []string
		for _, name := range slices.Sorted(maps.Keys(places)) {
			p := places[name]
			path := filepath.Join(dir, name, "a.go")
			e.opens(path, p.src)
			if before == nil {
				e.settle()
				before = e.found(dir, nil)
			}
			e.settle()
			a, ok := e.ignores(path, p.rule)[p.line]
			if !ok || a.Kind != "quickfix" || a.IsPreferred || a.Edit != nil {
				t.Errorf("%s: the action %s for line %d of\n%s", name, a.raw, p.line, p.src)
				continue
			}
			titles := 0
			for _, a := range e.listed(path, wholeFile) {
				if a.Title == ignoreTitle+p.rule {
					titles++
				}
			}
			if name == "twice" && titles != 1 {
				t.Errorf("%d actions for two findings of a rule on a line, want 1", titles)
			}
			a = e.chooses(a)
			for _, edit := range a.Edit.DocumentChanges[0].Edits {
				// VS Code would turn these spaces into tabs, and does so in the first edit.
				if snippets && name != "unformatted" && edit == a.Edit.DocumentChanges[0].Edits[0] && (edit.Snippet == nil || strings.HasPrefix(edit.Snippet.Value, " ")) {
					t.Errorf("%s: an edit starts with a space: %+v", name, edit)
				}
			}
			got := e.with(a, path, p.src)
			comment := "//golyze:ignore " + p.rule
			if snippets {
				comment += " " + reason
			}
			if want := strings.ReplaceAll(p.want, "COMMENT", comment); strings.Count(got, want) != 1 {
				t.Errorf("%s gives\n%s\nwant in it\n%s", name, got, want)
			}
			if accepts := gofmtAccepts(p.src); accepts != gofmtAccepts(got) || accepts == (name == "unformatted") {
				t.Errorf("%s: gofmt accepted it before: %v, but not after\n%s", name, accepts, got)
			}
			saved[path] = got
			for _, f := range e.files[path] {
				if f.Code == p.rule && f.Range.Start.Line+1 == p.line {
					gone = append(gone, path+": error: "+strings.TrimSpace(f.Message)+" ("+p.rule+")")
				}
			}
		}
		want := slices.Clone(before)
		for _, f := range gone {
			i := slices.Index(want, f)
			if i < 0 {
				t.Fatalf("golyze run did not find %s in\n%s", f, strings.Join(before, "\n"))
			}
			want = slices.Delete(want, i, i+1)
		}
		if !snippets {
			for path := range saved {
				want = append(want, path+": error: this comment gives no reason; write why after the rule IDs (golyze/suppression-reason)")
			}
		}
		slices.Sort(want)
		if got := e.found(dir, saved); !slices.Equal(got, want) {
			t.Errorf("snippets %v: golyze run finds\n%s\nwant\n%s", snippets, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		build := exec.Command("go", "build", "./...")
		build.Dir = savedCopy(t, dir, saved)
		if out, err := build.CombinedOutput(); err != nil {
			t.Errorf("%v: %s", err, out)
		}
		if len(e.messages) > 0 {
			t.Errorf("messages %q", e.messages)
		}
		e.quit()
	}
}

func gofmtAccepts(src string) bool {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	out, err := format.Source([]byte(src))
	return err == nil && string(out) == src
}

func TestLSPAddsACommentAfterAnEdit(t *testing.T) {
	const src = "// Package p is a test.\npackage p\n\nimport \"fmt\"\n\n// F is one.\nfunc F(s string, x interface{}) {\n\tfmt.Println(fmt.Sprintf(\"%s\", s), x)\n}\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": ignoreConfig, "a.go": src})
	dir := workingDir(t)
	path := filepath.Join(dir, "a.go")
	e := startEditor(t, "", false, dir)
	e.opens(path, src)
	e.settle()

	// Listed after the fix of the finding, and not with those of a whole file.
	var titles []string
	for _, a := range e.listed(path, wholeFile, "quickfix") {
		title, _, _ := strings.Cut(a.Title, ": ")
		titles = append(titles, title)
	}
	if want := []string{"Fix modernize/any", "Fix staticcheck/S1025", ignoreTitle + "modernize/any", ignoreTitle + "staticcheck/S1025"}; !slices.Equal(titles, want) {
		t.Errorf("actions %q, want %q", titles, want)
	}
	for _, a := range e.listed(path, wholeFile, "source.fixAll") {
		if a.Kind != fixAllKind || strings.Contains(string(a.raw), "golyze:ignore") {
			t.Errorf("%s", a.raw)
		}
	}

	add := func(text, line string) string {
		t.Helper()
		actions := e.listed(path, wholeFile)
		if len(actions) != 2 {
			t.Fatalf("%+v, want one for each finding and no fix", actions)
		}
		i := slices.IndexFunc(actions, func(a editorAction) bool { return a.Title == ignoreTitle+"staticcheck/S1025" })
		got := e.with(e.chooses(actions[i]), path, text)
		if want := strings.Replace(text, line, line+" //golyze:ignore staticcheck/S1025", 1); got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
		return got
	}
	const line = "\tfmt.Println(fmt.Sprintf(\"%s\", s), x)"
	above := strings.Replace(src, "// F is one.\n", "// 𝒳 is another.\nvar X = 1\n\n// F is one.\n", 1)
	e.edits(path, above)
	add(above, line)
	// The line of the finding itself is written again.
	rewritten := strings.Replace(above, line, "\tfmt.Println(1, fmt.Sprintf(\"%s\", s), x)", 1)
	e.edits(path, rewritten)
	old := e.listed(path, wholeFile)
	add(rewritten, "\tfmt.Println(1, fmt.Sprintf(\"%s\", s), x)")

	// In a menu that was open while the text changed.
	e.edits(path, above)
	if a := e.chooses(old[0]); a.Edit != nil || len(e.messages) != 1 || !strings.HasSuffix(e.messages[0], "the text changed since the action was offered") {
		t.Errorf("the edit %+v, messages %q", a.Edit, e.messages)
	}
	e.messages = nil

	// A finding stays while the package does not compile, and is covered.
	broken := above + "\nvar broken int = \"\"\n"
	e.saves(path, broken)
	e.settle()
	covered := add(broken, line)
	e.saves(path, covered)
	e.settle()
	if !slices.ContainsFunc(e.files[path], func(f editorFinding) bool { return f.Code == "modernize/any" }) {
		t.Fatalf("no finding stays: %+v", e.files[path])
	}
	if got := e.ignores(path, "staticcheck/S1025"); len(got) > 0 {
		t.Errorf("offered again: %+v", got)
	}
	if got := e.ignores(path, "modernize/any"); len(got) != 1 {
		t.Errorf("%d comments for the other finding, want 1", len(got))
	}

	// With a syntax error none can be placed.
	e.edits(path, covered+"\nfunc {\n")
	if got := e.listed(path, wholeFile); len(got) > 0 || len(e.files[path]) == 0 {
		t.Errorf("%+v for %d findings with a syntax error", got, len(e.files[path]))
	}
	e.quit()
}

func TestLSPOffersNoComment(t *testing.T) {
	files := map[string]string{
		"go.mod":       goMod,
		"asm/a.go":     "// Package p is a test.\npackage p\n\n// F is in assembly.\nfunc F(x int64)\n",
		"asm/a.s":      "TEXT ·F(SB),0,$0-16\n\tRET\n",
		".golyze.yaml": ignoreConfig,
		"own/a.go":     "// Package p is a test.\npackage p\n\n//golyze:ignore modernize/any\nvar a = 1\n\n//golyze:ignore no/such it is wrong\nvar b = 1\n",
		"line/a.go":    "// Package p is a test.\npackage p\n\nvar userId = 1\n\n//line b.go:7\nvar x interface{}\n",
		"line/b.go":    "package p\n\nvar y = 1\n\nvar z = 1\n\nvar v = 1\n",
		"clause/a.go":  "//go:build !never\n// +build linux\n\npackage p // of a\n",
	}
	module(t, files)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if name != ".golyze.yaml" {
			e.opens(filepath.Join(dir, name), files[name])
		}
	}
	e.settle()
	want := map[string][]string{
		"asm/a.s":     {"govet/asmdecl"},
		"own/a.go":    {"golyze/invalid-suppression", "golyze/suppression-reason", "golyze/unused-suppression"},
		"line/a.go":   {"staticcheck/ST1003"},
		"line/b.go":   {"modernize/any"},
		"clause/a.go": {"govet/buildtag", "staticcheck/ST1000"},
	}
	for name, rules := range want {
		path := filepath.Join(dir, name)
		shown := map[string]bool{}
		for _, f := range e.files[path] {
			shown[f.Code] = true
		}
		if got := slices.Sorted(maps.Keys(shown)); !slices.Equal(got, rules) {
			t.Errorf("%s has findings of %q, want %q", name, got, rules)
		}
		for _, a := range e.listed(path, wholeFile) {
			if strings.HasPrefix(a.Title, ignoreTitle) {
				t.Errorf("%s: %s", name, a.Title)
			}
		}
	}
	e.quit()
}
