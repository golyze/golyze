package cli

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/lettercase/lettercasetest"
)

// The rules of the tests: some about one package, one that needs the types of
// another package, one of the repository, and one at shadow.
var lspFiles = map[string]string{
	"go.mod":       "module example.com/m\n\ngo 1.27\n",
	".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  govet/unusedresult: error\n  staticcheck/S1002: warning\n  staticcheck/S1025: shadow\n  unused/unused-object: error\n  local/nopanic: error\n",
	rulesFile:      rulesOf(callsRule{Name: "nopanic", Func: "panic", Message: "Do not panic; return an error, or call log.Fatal."}),
	"a/a.go":       "package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n",
	"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nfunc G() {\n\ta.Load()\n}\n",
	"c/c.go":       "package c\n\nimport \"example.com/m/a\"\n\nfunc H() {\n\ta.Load()\n\t/* 日本語𝒳 */ panic(\"日本語\")\n}\n",
	// Nothing is open here.
	"d/d.go": "package d\n\nfunc unused() {}\n",
}

// lspEdits are texts that a file gets one after the other. After a broken one, a
// package does not compile, and golyze run shows less than the editor keeps.
var lspEdits = []struct {
	name, file, text string
	broken           bool
}{
	{"add a finding", "a/a.go", "package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n\nfunc F(b bool) bool { return b != false }\n\nfunc Same(b bool) bool { return b == true }\n", false},
	{"break the syntax", "a/a.go", "package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n\nfunc broken( {\n\nfunc Same(b bool) bool { return b == true }\n", true},
	{"repair it", "a/a.go", "package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n", false},
	{"rename a function", "a/a.go", "package a\n\n// Deprecated: do not.\nfunc Read() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n", true},
	{"rename its use in b", "b/b.go", "package b\n\nimport \"example.com/m/a\"\n\nfunc G() {\n\ta.Read()\n}\n", true},
	{"rename its use in c", "c/c.go", "package c\n\nimport \"example.com/m/a\"\n\nfunc H() {\n\ta.Read()\n\t/* 日本語𝒳 */ panic(\"日本語\")\n}\n", false},
	{"add an import", "b/b.go", "package b\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/a\"\n)\n\nfunc G() {\n\ta.Read()\n\terrors.New(\"x\")\n}\n", false},
	{"put text before a finding", "b/b.go", "package b\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/a\"\n)\n\nfunc G() {\n\t/* é日𝒳 */ a.Read()\n\terrors.New(\"x\")\n}\n", false},
	{"remove the findings", "b/b.go", "package b\n", false},
	{"add two findings on one line", "b/b.go", "package b\n\nfunc F(a, b bool) bool { return a == true || b == true }\n", false},
}

func TestLSPShowsWhatRunFinds(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	starts := func(utf8 bool) *editor {
		t.Helper()
		e := startEditor(t, "", utf8, dir)
		e.opens(at("a/a.go"), lspFiles["a/a.go"])
		e.settle()
		e.wantRun(dir, nil)
		if n := len(e.shows()); n != 5 {
			t.Errorf("utf8=%v: %d findings, want 5: %q", utf8, n, e.shows())
		}
		return e
	}
	// The encoding concerns only how a position is written.
	starts(true).quit()

	e := starts(false)
	if want := []string{"client/registerCapability"}; !slices.Equal(e.asked, want) {
		t.Errorf("the server asked for %q, want %q", e.asked, want)
	}
	for _, edit := range lspEdits {
		e.saves(at(edit.file), edit.text)
		e.settle()
		t.Log(edit.name)
		if !edit.broken {
			e.wantRun(dir, nil)
		}
	}
	if want := []string{
		"golyze did not analyze 3 packages of " + dir + ", because they or packages that they import do not compile.",
		"golyze did not analyze 2 packages of " + dir + ", because they or packages that they import do not compile.",
		"golyze did not analyze 1 package of " + dir + ", because it or a package that it imports does not compile.",
	}; !slices.Equal(e.messages, want) {
		t.Errorf("messages %q, want %q", e.messages, want)
	}
	e.quit()
}

// Package a, which b and c import, does not compile. The editor then keeps what
// it showed, moved with the lines, as golyze run would show it for code that
// compiles and has the same lines.
func TestLSPKeepsFindingsOfBrokenPackages(t *testing.T) {
	const a = "package a\n\n// Deprecated: do not.\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n\nfunc Other(b bool) bool { return b == true }\n"
	files := maps.Clone(lspFiles)
	files["a/a.go"] = a
	files["a/a_test.go"] = "package a\n"
	files["a/x_test.go"] = "package a_test\n"
	// SA1019 needs facts of a, which a package with a type error does not
	// give; golyze run then has no such finding in the packages that import it.
	files[".golyze.yaml"] = strings.NewReplacer("staticcheck/SA1019: error", "govet/unusedresult: { level: error, options: { funcs: [example.com/m/a.Load] } }", "  govet/unusedresult: error\n", "").Replace(files[".golyze.yaml"])
	module(t, files)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	e := startEditor(t, "", false, dir)
	e.opens(at("a/a.go"), a)
	for _, tc := range []struct{ name, file, broken string }{
		{"syntax", "a/a.go", "func broken( {"},
		{"types", "a/a.go", `var broken int = "one"`},
		{"tests", "a/a_test.go", "func broken( {"},
		{"external tests", "a/x_test.go", "func broken( {"},
	} {
		e.settle()
		e.wantRun(dir, nil)
		if len(e.shows()) < 5 {
			t.Fatalf("shows %q", e.shows())
		}

		// One edit breaks the package, adds a line above the findings, and
		// fixes one of them.
		fixed := "// TODO: above.\n" + strings.Replace(a, "b == true", "b", 1)
		texts := map[string]string{"a/a.go": fixed, "a/a_test.go": files["a/a_test.go"], "a/x_test.go": files["a/x_test.go"]}
		texts[tc.file] += "\n" + tc.broken + "\n"
		put(t, map[string]string{"a/a_test.go": texts["a/a_test.go"], "a/x_test.go": texts["a/x_test.go"]})
		e.saves(at("a/a.go"), texts["a/a.go"])
		e.settle()
		compiles := map[string]string{}
		for file, text := range texts {
			compiles[at(file)] = strings.Replace(text, tc.broken, "// "+tc.broken, 1)
		}
		e.wantRun(dir, compiles)

		// An importer that changes on disk meanwhile.
		moved := strings.Replace(files["c/c.go"], "func H", "// A line above.\n\nfunc H", 1)
		put(t, map[string]string{"c/c.go": moved})
		e.sees(at("c/c.go"))
		e.settle()
		compiles[at("c/c.go")] = moved
		e.wantRun(dir, compiles)

		put(t, map[string]string{"a/a_test.go": files["a/a_test.go"], "a/x_test.go": files["a/x_test.go"]})
		e.saves(at("a/a.go"), fixed)
		e.settle()
		if e.wantRun(dir, nil); t.Failed() {
			t.Fatalf("with an error in the %s", tc.name)
		}

		// As it was, for the next case.
		put(t, map[string]string{"c/c.go": files["c/c.go"]})
		e.sees(at("c/c.go"))
		e.saves(at("a/a.go"), a)
	}
	e.quit()
}

// A rename that is saved in one file, and is unsaved in the others.
func TestLSPReadsUnsavedFiles(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	unsaved := map[string]string{
		filepath.Join(dir, "b/b.go"): strings.Replace(lspFiles["b/b.go"], "Load", "Read", 1),
		filepath.Join(dir, "c/c.go"): "// A line above.\n" + strings.Replace(lspFiles["c/c.go"], "Load", "Read", 1),
		// Not on disk, and one that the build leaves out.
		filepath.Join(dir, "c/new.go"):       "package c\n\nfunc unusedToo() {}\n",
		filepath.Join(dir, "a/a_windows.go"): "package a\n\nfunc unusedThere() {}\n",
	}
	for path, text := range unsaved {
		e.edits(path, text)
	}
	e.saves(filepath.Join(dir, "a/a.go"), strings.Replace(lspFiles["a/a.go"], "Load", "Read", 1))
	e.settle()
	e.wantRun(dir, unsaved)
	if len(e.messages) > 0 {
		t.Errorf("messages %q", e.messages)
	}
	// Closed without saving, the text on disk counts, which is broken now.
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(filepath.Join(dir, "b/b.go"))})
	delete(unsaved, filepath.Join(dir, "b/b.go"))
	e.settle()
	e.wantRun(dir, unsaved)
}

// Bursts of changes and saves end the checks that run.
func TestLSPBursts(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	e := startEditor(t, "", false, dir)
	r := rand.New(rand.NewPCG(1, 2))
	for range 6 {
		for range 5 {
			edit := lspEdits[r.IntN(len(lspEdits))]
			e.saves(filepath.Join(dir, edit.file), edit.text)
			if r.IntN(2) == 0 {
				e.sees(filepath.Join(dir, edit.file), filepath.Join(dir, ".golyze.yaml"))
			}
			time.Sleep(time.Duration(r.IntN(150)) * time.Millisecond)
		}
		// A burst can end in code that does not compile.
		for _, file := range []string{"a/a.go", "b/b.go", "c/c.go"} {
			e.saves(filepath.Join(dir, file), lspFiles[file])
		}
		e.settle()
		e.wantRun(dir, nil)
	}
	e.saves(filepath.Join(dir, "a/a.go"), lspFiles["a/a.go"])
	e.quit()
	wantNothingLeft(t, temp)
}

// wantNothingLeft waits until no process has temp in its environment, and
// nothing is in it.
func wantNothingLeft(t *testing.T, temp string) {
	t.Helper()
	var left []string
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		left, _ = filepath.Glob(filepath.Join(temp, "*"))
		hidden, _ := filepath.Glob(filepath.Join(temp, ".*"))
		// An init function of a package that only the tests link makes this one.
		left = slices.DeleteFunc(append(left, hidden...), func(name string) bool { return filepath.Base(name) == "goimports" })
		// Where there is no /proc, only the files are checked.
		processes, _ := filepath.Glob("/proc/[0-9]*/environ")
		for _, p := range processes {
			if b, err := os.ReadFile(p); err == nil && strings.Contains(string(b), "TMPDIR="+temp) && p != fmt.Sprintf("/proc/%d/environ", os.Getpid()) {
				command, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "cmdline"))
				left = append(left, strings.ReplaceAll(string(command), "\x00", " "))
			}
		}
		if len(left) == 0 {
			return
		}
	}
	var files []string
	_ = filepath.WalkDir(temp, func(path string, _ os.DirEntry, _ error) error { files = append(files, path); return nil })
	t.Errorf("left behind: %q, with %q", left, files)
}

// hangingCC is a C compiler that hangs when the cgo tool runs it, which has a
// process group of its own. The go command runs one before, for its version.
func hangingCC(dir, when string) string {
	return "#!/bin/sh\nif " + when + "ps -o comm= -p $PPID | grep -q cgo; then echo $$ >> " + dir + "/pids; exec sleep 600; fi\nexec cc \"$@\"\n"
}

// The C compiler has a process group of its own, below the one of the check.
func TestLSPKilledDuringCgo(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(e *editor)
	}{
		{"killed", func(e *editor) { _ = e.cmd.Process.Kill(); _ = e.cmd.Wait() }},
		{"quit", (*editor).quit},
	} {
		t.Run(tc.name, func(t *testing.T) {
			module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules: {}\n", "a.go": "package m\n\n// int f(void) { return 1; }\nimport \"C\"\n\nfunc F() { C.f() }\n"})
			dir := workingDir(t)
			put(t, map[string]string{"cc.sh": hangingCC(dir, "")})
			if err := os.Chmod("cc.sh", 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("CC", filepath.Join(dir, "cc.sh"))
			t.Setenv("CGO_ENABLED", "1")
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			e := startEditor(t, "", false, dir)
			e.opens(filepath.Join(dir, "a.go"), "package m\n")
			e.saves(filepath.Join(dir, "a.go"), "package m\n\n// int f(void) { return 1; }\nimport \"C\"\n\nfunc F() { C.f() }\n")
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
				if b, _ := os.ReadFile("pids"); len(b) > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the C compiler did not run")
				}
			}
			tc.end(e)
			wantNothingLeft(t, temp)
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
		})
	}
}

func TestLSPTrust(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	mine, theirs, plain := filepath.Join(dir, "mine"), filepath.Join(dir, "theirs"), filepath.Join(dir, "plain")
	files := map[string]string{}
	for _, name := range []string{"go.mod", ".golyze.yaml", "d/d.go"} {
		text := lspFiles[name]
		if name == ".golyze.yaml" {
			text = "rules:\n  unused/unused-object: error\n"
		}
		files["mine/"+name], files["theirs/"+name] = text, text
		if name != ".golyze.yaml" {
			files["plain/"+name] = text
		}
	}
	put(t, files)
	if err := os.Symlink("../theirs", filepath.Join(mine, "link")); err != nil {
		t.Fatal(err)
	}
	// A go command that says that it ran, for the server alone.
	put(t, map[string]string{"bin/go": "#!/bin/sh\ntouch " + dir + "/ran\nexit 1\n"})
	if err := os.Chmod("bin/go", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	e := startEditor(t, "", false, mine)
	for _, path := range []string{filepath.Join(theirs, "d/d.go"), filepath.Join(mine, "link/d/d.go"), filepath.Join(plain, "d/d.go")} {
		e.opens(path, lspFiles["d/d.go"])
		e.saves(path, lspFiles["d/d.go"]+"\n")
		e.sees(path)
	}
	e.request("golyze/none", nil)
	children := exec.Command("pgrep", "-P", strconv.Itoa(e.cmd.Process.Pid))
	if out, err := children.Output(); err == nil {
		t.Errorf("processes %s", out)
	}
	if len(e.messages) != 2 || !strings.Contains(e.messages[0], "add \""+theirs+"\" to the list `trusted`") || len(e.files) > 0 || e.checks > 0 {
		t.Errorf("messages %q, files %q, %d checks", e.messages, keysOf(e.files), e.checks)
	}
	if _, err := os.Stat("ran"); err == nil {
		t.Error("the go command ran")
	}
	e.opens(filepath.Join(mine, "d/d.go"), lspFiles["d/d.go"])
	e.settle()
	if _, err := os.Stat("ran"); err != nil {
		t.Error("the go command did not run in the trusted module, so this test shows nothing")
	}
}

// A link from elsewhere into a trusted directory applies nothing from elsewhere.
func TestLSPTrustByALink(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	const unused = "rules:\n  unused/unused-object: error\n"
	put(t, map[string]string{
		"mine/.golyze.yaml":   "rules:\n  staticcheck/S1002: warning\n",
		"mine/sub/go.mod":     goMod,
		"mine/sub/a.go":       "package m\n\nfunc Same(b bool) bool { return b == true }\n\nfunc unused() {}\n",
		"theirs/.golyze.yaml": unused,
		"other/go.mod":        goMod,
		"other/a.go":          "package m\n\nfunc unused() {}\n",
		"other/.golyze.yaml":  unused,
	})
	link := filepath.Join(dir, "theirs/link")
	if err := os.Symlink("../mine/sub", link); err != nil {
		t.Fatal(err)
	}
	e := startEditor(t, "", false, filepath.Join(dir, "mine"))
	path := filepath.Join(link, "a.go")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	e.opens(path, string(b))
	e.settle()
	if got := e.shows(); len(got) != 1 || !strings.Contains(got[0], path+":3:") || !strings.Contains(got[0], "S1002") {
		t.Errorf("shows %q, want the finding of mine/.golyze.yaml", got)
	}
	// Trust is not kept when the link leads elsewhere.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../other", link); err != nil {
		t.Fatal(err)
	}
	e.saves(path, "package m\n\nfunc unused() {}\n")
	e.settle()
	if got := e.shows(); len(got) != 0 {
		t.Errorf("shows %q for a module that is not trusted", got)
	}
}

// A nested go.mod takes files from a module, and gives them back.
func TestLSPNestedModule(t *testing.T) {
	files := maps.Clone(lspFiles)
	files["n/n.go"] = "package n\n\nfunc unused() {}\n"
	module(t, files)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "n/n.go")
	e.opens(path, files["n/n.go"])
	e.settle()
	e.wantRun(dir, nil)
	all := e.shows()
	for range 3 {
		put(t, map[string]string{"n/go.mod": "module example.com/n\n"})
		e.sees(filepath.Join(dir, "n/go.mod"))
		e.settle()
		if got := e.shows(); !slices.Equal(got, all) {
			t.Fatalf("shows %q with n/go.mod, want %q", got, all)
		}
		if err := os.Remove("n/go.mod"); err != nil {
			t.Fatal(err)
		}
		e.sees(filepath.Join(dir, "n/go.mod"))
		e.settle()
		if got := e.shows(); !slices.Equal(got, all) {
			t.Fatalf("shows %q without n/go.mod, want %q", got, all)
		}
	}
}

// A module whose check failed keeps findings that another one has replaced.
func TestLSPNestedModuleAfterAFailure(t *testing.T) {
	files := maps.Clone(lspFiles)
	files["n/n.go"] = "package n\n\nimport \"example.com/m/a\"\n\nvar X = a.Load\n\nfunc unused() {}\n"
	module(t, files)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "n/n.go")
	e.opens(path, files["n/n.go"])
	e.settle()
	e.wantRun(dir, nil)
	mods := []string{filepath.Join(dir, "go.mod"), filepath.Join(dir, "n/go.mod")}
	put(t, map[string]string{"go.mod": "broken\n", "n/go.mod": "module example.com/n\n"})
	e.sees(mods...)
	e.settle()
	if len(e.files[path]) > 0 {
		t.Fatalf("shows %v for a package that does not compile", e.files[path])
	}
	put(t, map[string]string{"go.mod": files["go.mod"]})
	if err := os.Remove("n/go.mod"); err != nil {
		t.Fatal(err)
	}
	e.sees(mods...)
	e.settle()
	e.wantRun(dir, nil)
}

func TestLSPNewModule(t *testing.T) {
	files := maps.Clone(lspFiles)
	delete(files, "go.mod")
	module(t, nil)
	dir := filepath.Join(workingDir(t), "new")
	for name, text := range files {
		put(t, map[string]string{"new/" + name: text})
	}
	e := startEditor(t, "", false, dir)
	e.opens(filepath.Join(dir, "a/a.go"), files["a/a.go"])
	e.settle()
	if e.checks > 0 {
		t.Fatalf("%d checks without a go.mod", e.checks)
	}
	put(t, map[string]string{"new/go.mod": lspFiles["go.mod"]})
	e.sees(filepath.Join(dir, "go.mod"))
	e.settle()
	e.wantRun(dir, nil)
}

// The go command would list a linked directory that has unsaved text, and golyze
// then apply the .golyze.yaml and the Go rules there.
func TestLSPUnsavedBelowALink(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	put(t, map[string]string{
		"mine/go.mod":         goMod,
		"mine/.golyze.yaml":   "rules:\n  staticcheck/S1002: warning\n",
		"mine/m.go":           "package m\n",
		"theirs/.golyze.yaml": "rules:\n  unused/unused-object: error\n",
		"theirs/a.go":         "package a\n",
	})
	if err := os.Symlink("../theirs", "mine/link"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOLYZE_LISTER", "go")
	e := startEditor(t, "", false, filepath.Join(dir, "mine"))
	e.opens(filepath.Join(dir, "mine/link/a.go"), "package a\n\nfunc unused() {}\n")
	e.opens(filepath.Join(dir, "mine/link/new/b.go"), "package b\n\nfunc unused() {}\n")
	e.settle()
	if got := e.shows(); len(got) != 0 || len(e.messages) != 0 {
		t.Errorf("shows %q, messages %q", got, e.messages)
	}
}

// The editor's name for a module can lead through a symbolic link, which its
// findings then do too.
func TestLSPThroughALink(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	files := map[string]string{}
	for name, text := range lspFiles {
		files["real/"+name] = text
	}
	put(t, files)
	if err := os.Symlink("real", "link"); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	for _, trusted := range []string{link, filepath.Join(dir, "real")} {
		e := startEditor(t, "", false, trusted)
		path := filepath.Join(link, "a/a.go")
		e.opens(path, lspFiles["a/a.go"])
		e.settle()
		e.wantRun(link, nil)
		text := strings.Replace(lspFiles["a/a.go"], "Load", "Read", 1)
		e.edits(path, text)
		want := slices.DeleteFunc(e.shows(), func(s string) bool { return strings.HasPrefix(s, filepath.Join(link, "b/b.go")+":") })
		e.saves(filepath.Join(link, "b/b.go"), "package b\n")
		e.settle()
		// Package c does not compile now, and keeps its findings under the link.
		if got := e.shows(); !slices.Equal(got, want) {
			t.Errorf("shows %q, want %q", got, want)
		}
		put(t, map[string]string{"real/b/b.go": lspFiles["b/b.go"]})
	}
}

// Where case does not count, an editor can open a file by another name than the
// disk has.
func TestLSPOtherLetterCase(t *testing.T) {
	const src = "package pkg\n\nvar V interface{}\n"
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/any: error\n", "pkg/a.go": src, "pkg/b.go": "package pkg\n"})
	lettercasetest.Need(t, "PKG/A.go")
	dir := workingDir(t)
	for _, name := range []string{"pkg/A.go", "PKG/a.go"} {
		e := startEditor(t, "", false, dir)
		// Its check sends the findings of a.go under the name on disk.
		e.opens(filepath.Join(dir, "pkg/b.go"), "package pkg\n")
		e.settle()
		path := filepath.Join(dir, name)
		e.opens(path, "// Unsaved.\n"+src)
		e.settle()
		want := []string{path + ":4:6: error: any: interface{} can be replaced by any (modernize/any)"}
		if got := e.shows(); !slices.Equal(got, want) {
			t.Errorf("%s: shows %q, want %q", name, got, want)
		}
		for _, kind := range []string{"quickfix", fixAllKind} {
			got := e.actions(path, kind)
			if len(got) != 1 {
				t.Fatalf("%s: %s: %+v, want one; messages %q", name, kind, got, e.messages)
			}
			if text := e.with(e.chooses(got[0]), path, "// Unsaved.\n"+src); text != "// Unsaved.\npackage pkg\n\nvar V any\n" {
				t.Errorf("%s: %s gives %q", name, kind, text)
			}
		}
		// The name that the document was opened by leads nowhere any more.
		if err := os.Remove("pkg/a.go"); err != nil {
			t.Fatal(err)
		}
		e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
		e.settle()
		if got := e.shows(); len(got) > 0 {
			t.Errorf("%s: shows %q after it was closed", name, got)
		}
		e.quit()
		put(t, map[string]string{"pkg/a.go": src})
	}
}

func TestLSPChecksOnlyWithAConfiguration(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod + "\nignore ./gen\n", "a.go": "package m\n\nfunc unused() {}\n", "gen/.golyze.yaml": "rules: {}\n", "gen/g.go": "package gen\n", "testdata/.golyze.yaml": "rules: {}\n", "testdata/x.go": "package x\n"})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	e.opens(filepath.Join(dir, "a.go"), "package m\n\nfunc unused() {}\n")
	e.settle()
	if want := "golyze checks nothing in " + dir + ": no Go file has a .golyze.yaml in its directory or above"; !slices.Contains(e.logged, want) || len(e.files) > 0 {
		t.Errorf("logged %q, want %q; files %q", e.logged, want, keysOf(e.files))
	}
	put(t, map[string]string{"sub/.golyze.yaml": "rules:\n  unused/unused-object: error\n", "sub/s.go": "package sub\n\nfunc unused() {}\n"})
	e.sees(filepath.Join(dir, "sub/.golyze.yaml"))
	e.settle()
	e.wantRun(dir, nil)
	if len(e.shows()) == 0 {
		t.Error("no findings with a .golyze.yaml")
	}
	if err := os.Remove("sub/.golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	e.sees(filepath.Join(dir, "sub/.golyze.yaml"))
	e.settle()
	if len(e.shows()) > 0 {
		t.Errorf("shows %q without a .golyze.yaml", e.shows())
	}
}

func TestLSPChangesOnDisk(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "a/a.go")
	e.opens(path, lspFiles["a/a.go"])
	e.settle()

	// The notice about a file that was just saved.
	e.saves(path, lspEdits[0].text)
	e.settle()
	before := e.checks
	e.sees(path)
	e.request("golyze/none", nil)
	if e.checks != before || len(e.running) > 0 {
		t.Error("the notice about a saved file started a check")
	}

	// A file that is not open, by another program.
	put(t, map[string]string{"d/d.go": "package d\n\n// One line more.\nfunc unused() {}\n"})
	e.sees(filepath.Join(dir, "d/d.go"))
	e.settle()
	e.wantRun(dir, nil)

	for _, change := range []map[string]string{
		{".golyze.yaml": "rules:\n  unused/unused-object: warning\n  local/nopanic: error\n"},
		{rulesFile: strings.ReplaceAll(lspFiles[rulesFile], "Do not", "Never")},
	} {
		put(t, change)
		for name := range change {
			e.sees(filepath.Join(dir, name))
		}
		e.settle()
		e.wantRun(dir, nil)
	}
}

// A configuration can extend one that is neither above nor below the module, and
// gets its rules along with its levels.
func TestLSPExtendedConfiguration(t *testing.T) {
	rules := "shared/" + rulesFile
	panics := func(message string) string {
		return rulesOf(callsRule{Name: "nopanic", Func: "panic", Message: message})
	}
	// Not every configuration that is extended has the name .golyze.yaml.
	module(t, map[string]string{
		"shared/.golyze.yaml":  "extends: [./lint/base.yml]\n",
		"shared/lint/base.yml": "rules:\n  staticcheck/S1002: warning\n",
		rules:                  panics("Do not panic."),
		"app/go.mod":           "module example.com/app\n\ngo 1.27\n",
		"app/.golyze.yaml":     "extends: [../shared/.golyze.yaml]\nrules:\n  local/nopanic: error\n",
		"app/a.go":             "package app\n\nfunc Same(b bool) bool { return b == true }\n\nfunc P() { panic(1) }\n",
	})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	at := func(name string) string { return filepath.Join(dir, name) }
	b, err := os.ReadFile("app/a.go")
	if err != nil {
		t.Fatal(err)
	}
	e.opens(at("app/a.go"), string(b))
	e.settle()
	// golyze run in app, on a copy that has what it extends.
	wantRun := func() {
		t.Helper()
		if got, want := e.shows(), e.runsOn(dir, nil, "app"); !slices.Equal(got, want) {
			t.Errorf("the editor shows %q and golyze run %q", got, want)
		}
	}
	wantRun()
	if len(e.shows()) != 2 {
		t.Fatalf("shows %q", e.shows())
	}

	for _, change := range []struct {
		file, text string
		saved      bool // in the editor, instead of by another program
	}{
		{rules, panics("Never panic."), false},
		{"shared/lint/base.yml", "rules:\n  staticcheck/S1002: error\n", false},
		{"shared/.golyze.yaml", "rules:\n  staticcheck/S1002: off\n", true},
	} {
		if change.saved {
			e.saves(at(change.file), change.text)
		} else {
			put(t, map[string]string{at(change.file): change.text})
			e.sees(at(change.file))
		}
		e.settle()
		wantRun()
	}

	// The module does not extend this one any more.
	before := e.checks
	e.sees(at("shared/lint/base.yml"))
	e.request("golyze/none", nil)
	if e.checks != before || len(e.running) > 0 {
		t.Error("a change of a file that no configuration extends started a check")
	}
}

// An editor drops what it shows with a file that it opens again, and moves
// underlines along with an edit.
func TestLSPSendsAFileAgain(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "d/d.go")
	e.opens(path, lspFiles["d/d.go"])
	e.settle()
	count := func(what string, want int) {
		t.Helper()
		if got := e.sent[path]; got != want {
			t.Errorf("%s: sent %d times, want %d", what, got, want)
		}
	}
	count("opened", 1)
	e.saves(path, lspFiles["d/d.go"])
	e.settle()
	count("saved without a change", 1)
	e.saves(path, lspFiles["d/d.go"]+"\n// More.\n")
	e.settle()
	count("another text with the same findings", 2)
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
	e.settle()
	count("closed", 3)
	e.opens(path, lspFiles["d/d.go"]+"\n// More.\n")
	e.settle()
	count("opened again", 4)
	e.wantRun(dir, nil)
}

func TestLSPCannotCheck(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "a/a.go")
	e.opens(path, lspFiles["a/a.go"])
	e.settle()
	found := e.shows()
	put(t, map[string]string{".golyze.yaml": "rules:\n  unused/unused-object: error\n  govet/unchecked: error\n"})
	for range 2 {
		e.sees(filepath.Join(dir, ".golyze.yaml"))
		e.settle()
	}
	if len(e.messages) != 1 || !strings.Contains(e.messages[0], filepath.Join(dir, ".golyze.yaml")+":3") {
		t.Errorf("messages %q, want one that names line 3 of .golyze.yaml", e.messages)
	}
	if got := e.shows(); !slices.Equal(got, found) {
		t.Errorf("the findings changed to %q", got)
	}
	put(t, map[string]string{".golyze.yaml": lspFiles[".golyze.yaml"]})
	e.sees(filepath.Join(dir, ".golyze.yaml"))
	e.settle()
	e.wantRun(dir, nil)
}

// A Go file that go cannot read fails golyze run, but not the check of an
// editor, which has the findings of the other packages. The cache holds nothing
// of that for golyze run.
func TestLSPWithAFileThatGoCannotRead(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "a/a.go")
	e.opens(path, lspFiles["a/a.go"])
	e.settle()
	found := e.shows()
	put(t, map[string]string{"new/n.go": "//go:build linux ||\n\npackage n\n"})
	e.sees(filepath.Join(dir, "new/n.go"))
	e.settle()
	if got := e.shows(); !slices.Equal(got, found) || len(e.messages) > 0 {
		t.Errorf("shows %q with the messages %q, want %q", got, e.messages, found)
	}
	const want = "golyze: go list: new/n.go: parsing //go:build line: "
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, want) {
		t.Errorf("golyze run: exit %d, stderr %q, want %q", code, stderr, want)
	}
}

func TestLSPWithoutGo(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	t.Setenv("PATH", t.TempDir())
	e := startEditor(t, "", false, dir)
	e.opens(filepath.Join(dir, "a/a.go"), lspFiles["a/a.go"])
	e.settle()
	if len(e.messages) != 1 || !strings.Contains(e.messages[0], `"go": executable file not found in $PATH`) {
		t.Errorf("messages %q, want one about go", e.messages)
	}
}

func TestLSPInvalidTrust(t *testing.T) {
	module(t, nil)
	e := startEditor(t, "", false, "relative")
	if m := e.request("golyze/none", nil); m.Error == nil || !strings.Contains(m.Error.Message, "initialize") {
		t.Errorf("got %+v, want a server that is not initialized", m)
	}
}

// brokenRule is a Go rule that does what the text of a file says, and tells the
// process that it runs in.
const brokenRule = `package rules

import (
	"os"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	for _, f := range pass.Files {
		text, err := os.ReadFile(pass.Fset.PositionFor(f.Pos(), false).Filename)
		if err != nil {
			return nil, err
		}
		switch {
		case strings.Contains(string(text), "// panic"):
			panic("no")
		case strings.Contains(string(text), "// crash"):
			go panic("no")
			select {}
		case HANG && strings.Contains(string(text), "// hang"):
			pid := os.Getenv("TEST_PID")
			_ = os.WriteFile(pid+".tmp", []byte(strconv.Itoa(os.Getpid())), 0o644)
			_ = os.Rename(pid+".tmp", pid)
			for {
			}
		}
		pass.Reportf(f.Name.Pos(), "found")
	}
	return nil, nil
}}}
`

func TestLSPWithGoRules(t *testing.T) {
	hangs, repaired := strings.Replace(brokenRule, "HANG", "true", 1), strings.Replace(brokenRule, "HANG", "false", 1)
	bin := goRuleModule(t, hangs)
	dir := workingDir(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEST_PID", filepath.Join(dir, "pid"))
	const src = "package main\n\nfunc main() {}\n"
	path := filepath.Join(dir, "main.go")
	put(t, map[string]string{"a/a.go": "package a\n"})
	e := startEditor(t, bin, false, dir)
	e.opens(path, src)
	e.settle()
	e.wantRun(dir, nil)
	if len(e.shows()) != 2 {
		t.Fatalf("shows %q, messages %q", e.shows(), e.messages)
	}

	// A rule that panics names its package, and the others keep their findings.
	e.saves(path, src+"// panic\n")
	e.settle()
	if len(e.messages) != 1 || !strings.Contains(e.messages[0], "example.com/m: local/r: panic: no") || strings.Contains(e.messages[0], "goroutine") {
		t.Errorf("messages %q, want one that names the package and the rule", e.messages)
	}
	if got := e.shows(); len(got) != 1 {
		t.Errorf("shows %q, want the finding of the other package", got)
	}
	// One that ends the process of the check leaves the server, and the findings.
	e.saves(path, src+"// crash\n")
	e.settle()
	if len(e.messages) != 2 || !strings.Contains(e.messages[1], "golyze could not check "+dir) || !strings.Contains(e.messages[1], ": panic: ") {
		t.Errorf("messages %q", e.messages)
	}

	// The unsaved text counts for a rule that reads the file itself.
	hang := func() int {
		_ = os.Remove("pid")
		e.saves(path, src+"// hang\n")
		return waitForPID(t, e.cmd, &e.log)
	}
	pid := hang()
	put(t, map[string]string{".golyze/rules/rules.go": repaired})
	e.sees(filepath.Join(dir, ".golyze/rules/rules.go"))
	e.settle()
	e.wantRun(dir, nil)
	if len(e.shows()) != 2 {
		t.Errorf("shows %q after the repair", e.shows())
	}
	wantGone(t, pid)

	// Rules that do not build.
	put(t, map[string]string{".golyze/rules/rules.go": "package rules\n\nvar Analyzers = nope\n"})
	e.sees(filepath.Join(dir, ".golyze/rules/rules.go"))
	e.settle()
	if got := e.messages[len(e.messages)-1]; !strings.Contains(got, "undefined: nope") || len(e.shows()) != 2 {
		t.Errorf("message %q, shows %q", got, e.shows())
	}

	put(t, map[string]string{".golyze/rules/rules.go": hangs})
	pid = hang()
	if err := e.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wantGone(t, pid)
	wantNothingLeft(t, temp)
}

// The golyze with the Go rules runs the C compiler too.
func TestLSPKilledDuringCgoWithGoRules(t *testing.T) {
	bin := goRuleModule(t, strings.Replace(brokenRule, "HANG", "false", 1))
	dir := workingDir(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	t.Setenv("CGO_ENABLED", "1")
	put(t, map[string]string{"cc.sh": hangingCC(dir, "[ -e "+dir+"/hang ] && ")})
	if err := os.Chmod("cc.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", filepath.Join(dir, "cc.sh"))
	e := startEditor(t, bin, false, dir)
	path := filepath.Join(dir, "c/c.go")
	src := "package c\n\n// int f(void) { return 1; }\nimport \"C\"\n\nfunc F() { C.f() }\n"
	put(t, map[string]string{"c/c.go": src})
	e.opens(path, src)
	e.settle()
	put(t, map[string]string{"hang": ""})
	e.saves(path, strings.Replace(src, "return 1", "return 2", 1))
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(10 * time.Millisecond) {
		if b, _ := os.ReadFile("pids"); len(b) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the C compiler did not run")
		}
	}
	time.Sleep(300 * time.Millisecond)
	if err := e.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	wantNothingLeft(t, temp)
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

// wantGone waits for a killed process, which is there until init has waited for
// it.
func wantGone(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("process %d is left", pid)
		}
	}
}

var workspaceFiles = map[string]string{
	"go.work":      "go 1.27\n\nuse (\n\t./one\n\t./two\n\t./three\n\t./four\n)\n",
	".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n  unused/unused-object: error\n",
	"one/go.mod":   "module example.com/one\n\ngo 1.27\n",
	"one/a.go":     "package one\n\n// Deprecated: do not.\nfunc A() error { return nil }\n",
	"one/b.go":     "package one\n",
	"two/go.mod":   "module example.com/two\n\ngo 1.27\n",
	"two/a.go":     "package two\n\nimport \"example.com/one\"\n\nfunc G() {\n\tone.A()\n}\n",
	// It does not depend on one.
	"three/go.mod": "module example.com/three\n\ngo 1.27\n",
	"three/a.go":   "package three\n\nfunc unused() {}\n",
	// It depends on one by way of two.
	"four/go.mod": "module example.com/four\n\ngo 1.27\n",
	"four/a.go":   "package four\n\nimport \"example.com/two\"\n\nfunc H() { two.G() }\n\nfunc unused() {}\n",
}

// checked returns the modules that were checked since the line of the log, in
// order, by the names of their directories.
func (e *editor) checkedSince(line int) []string {
	var out []string
	for _, l := range e.logged[line:] {
		if dir, ok := strings.CutPrefix(l, "golyze is checking "); ok {
			out = append(out, filepath.Base(dir))
		}
	}
	return out
}

// wantRuns compares with golyze run in each of the modules below dir.
func (e *editor) wantRuns(dir string, unsaved map[string]string, modules ...string) {
	e.t.Helper()
	var want []string
	for _, m := range modules {
		want = append(want, e.runsOn(dir, unsaved, m)...)
	}
	slices.Sort(want)
	if got := e.shows(); !slices.Equal(got, want) {
		e.t.Errorf("the editor shows\n%s\nand golyze run\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestLSPWorkspace(t *testing.T) {
	module(t, workspaceFiles)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	all := []string{"one", "two", "three", "four"}
	e := startEditor(t, "", false, dir)
	for _, name := range []string{"one/a.go", "two/a.go", "three/a.go", "four/a.go"} {
		e.opens(at(name), workspaceFiles[name])
		e.settle()
	}
	e.wantRuns(dir, nil, all...)

	// The finding in two goes and comes back with a change of one.
	for _, text := range []string{"package one\n\nfunc A() {}\n", workspaceFiles["one/a.go"]} {
		line := len(e.logged)
		e.saves(at("one/a.go"), text)
		e.settle()
		e.wantRuns(dir, nil, all...)
		// The write and the save can each start a check of one. The others
		// start when it is done.
		got := e.checkedSince(line)
		done := slices.IndexFunc(e.logged[line:], func(l string) bool { return strings.HasPrefix(l, "golyze checked "+at("one")+" ") })
		early := e.checkedSince(line)[:len(got)-len(e.checkedSince(line+done))]
		if got = slices.Compact(got); len(got) != 3 || got[0] != "one" || slices.Contains(got, "three") || done < 0 || !slices.Equal(slices.Compact(early), []string{"one"}) {
			t.Errorf("logged %q, want one first, then two and four", e.logged[line:])
		}
	}

	// The same after a change on disk.
	put(t, map[string]string{"one/a.go": "package one\n\nfunc A() {}\n"})
	e.edits(at("one/a.go"), "package one\n\nfunc A() {}\n")
	e.sees(at("one/a.go"))
	e.settle()
	e.wantRuns(dir, nil, all...)

	// Unsaved text of one counts for two, when another file is saved, and no
	// longer when it is closed.
	e.edits(at("one/a.go"), workspaceFiles["one/a.go"])
	e.saves(at("one/b.go"), "package one\n")
	e.settle()
	unsaved := map[string]string{at("one/a.go"): workspaceFiles["one/a.go"]}
	e.wantRuns(dir, unsaved, all...)
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(at("one/a.go"))})
	e.settle()
	e.wantRuns(dir, nil, all...)

	// Undone after two has read it.
	e.opens(at("one/a.go"), workspaceFiles["one/a.go"])
	e.settle()
	e.edits(at("one/a.go"), "package one\n\nfunc A() {}\n")
	e.saves(at("one/b.go"), "package one\n")
	e.settle()
	e.wantRuns(dir, map[string]string{at("one/a.go"): "package one\n\nfunc A() {}\n"}, all...)
	e.edits(at("one/a.go"), workspaceFiles["one/a.go"])
	e.settle()
	e.wantRuns(dir, nil, all...)

	// With only its go.mod open, two is still checked.
	e.opens(at("two/go.mod"), workspaceFiles["two/go.mod"])
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(at("two/a.go"))})
	e.settle()
	for _, text := range []string{"package one\n\nfunc A() {}\n", workspaceFiles["one/a.go"]} {
		e.saves(at("one/a.go"), text)
		e.settle()
		e.wantRuns(dir, nil, all...)
	}

	// Without an open file, four loses its finding and is not checked.
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(at("four/a.go"))})
	e.settle()
	e.wantRuns(dir, nil, all...)
	line := len(e.logged)
	e.saves(at("one/a.go"), workspaceFiles["one/a.go"])
	e.settle()
	if got := slices.Compact(e.checkedSince(line)); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("checked %q", got)
	}
	e.wantRuns(dir, nil, "one", "two", "three")
	if len(e.messages) > 0 {
		t.Errorf("messages %q", e.messages)
	}

	// While one does not compile, two keeps its finding, also when the check of
	// another module has nothing to show.
	kept := e.shows()
	e.saves(at("one/a.go"), "package one\n\nfunc broken( {\n")
	e.settle()
	e.saves(at("three/a.go"), workspaceFiles["three/a.go"])
	e.settle()
	if got := e.shows(); !slices.Equal(got, kept) {
		t.Errorf("shows %q, want %q", got, kept)
	}
	e.quit()
}

// Without a go.work, a module takes others from the directories that its go.mod names.
func TestLSPReplacedModules(t *testing.T) {
	t.Setenv("GOWORK", "")
	files := maps.Clone(workspaceFiles)
	delete(files, "go.work")
	files["two/go.mod"] += "\nrequire example.com/one v0.0.0\n\nreplace example.com/one => ../one\n"
	files["four/go.mod"] += "\nrequire (\n\texample.com/one v0.0.0 // indirect\n\texample.com/two v0.0.0\n)\n\nreplace (\n\texample.com/one => ../one\n\texample.com/two => ../two\n)\n"
	module(t, files)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	all := []string{"one", "two", "three", "four"}
	e := startEditor(t, "", false, dir)
	for _, name := range all {
		e.opens(at(name+"/a.go"), files[name+"/a.go"])
		e.settle()
	}
	e.wantRuns(dir, nil, all...)
	const undeprecated = "package one\n\nfunc A() error { return nil }\n"
	for _, text := range []string{undeprecated, files["one/a.go"]} {
		line, before := len(e.logged), e.shows()
		e.saves(at("one/a.go"), text)
		e.settle()
		e.wantRuns(dir, nil, all...)
		if slices.Equal(e.shows(), before) {
			t.Errorf("still shows %q", before)
		}
		if got := e.checkedSince(line); got[0] != "one" || slices.Contains(got, "three") {
			t.Errorf("checked %q, want one first, then two and four", got)
		}
	}
	// Unsaved text of one counts for two.
	e.edits(at("one/a.go"), undeprecated)
	e.saves(at("two/a.go"), files["two/a.go"])
	e.settle()
	e.wantRuns(dir, map[string]string{at("one/a.go"): undeprecated}, all...)
	// Nor does it any more when the edit is undone, which no check of one has read.
	e.edits(at("one/a.go"), files["one/a.go"])
	e.settle()
	e.wantRuns(dir, nil, all...)
	if len(e.messages) > 0 {
		t.Errorf("messages %q", e.messages)
	}
	e.quit()
}

// go builds with the directory for the version that go.mod requires, and the one for all
// others comes last in the file.
func TestLSPModuleReplacedForAVersion(t *testing.T) {
	t.Setenv("GOWORK", "")
	files := maps.Clone(workspaceFiles)
	delete(files, "go.work")
	files["two/go.mod"] += "\nrequire example.com/one v0.0.0\n\nreplace (\n\texample.com/one v0.0.0 => ../one\n\texample.com/one => ../three\n)\n"
	module(t, files)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	e := startEditor(t, "", false, dir)
	for _, name := range []string{"one", "two"} {
		e.opens(at(name+"/a.go"), files[name+"/a.go"])
		e.settle()
	}
	e.wantRuns(dir, nil, "one", "two")
	line, before := len(e.logged), e.shows()
	e.saves(at("one/a.go"), "package one\n\nfunc A() error { return nil }\n")
	e.settle()
	e.wantRuns(dir, nil, "one", "two")
	if slices.Equal(e.shows(), before) {
		t.Errorf("still shows %q", before)
	}
	if got := e.checkedSince(line); !slices.Contains(got, "two") {
		t.Errorf("checked %q, want two as well", got)
	}
	e.quit()
}

// A module of the workspace that depends on the saved one, but is not trusted.
func TestLSPWorkspaceTrust(t *testing.T) {
	module(t, workspaceFiles)
	dir := workingDir(t)
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	// A go command that notes where it ran.
	put(t, map[string]string{"bin/go": "#!/bin/sh\npwd -P >>" + dir + "/ran\nexec " + goTool + " \"$@\"\n"})
	if err := os.Chmod("bin/go", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin")+":"+os.Getenv("PATH"))
	at := func(name string) string { return filepath.Join(dir, name) }
	e := startEditor(t, "", false, at("one"))
	e.opens(at("two/a.go"), workspaceFiles["two/a.go"])
	e.opens(at("one/a.go"), workspaceFiles["one/a.go"])
	e.settle()
	e.saves(at("one/a.go"), "package one\n\nfunc A() {}\n")
	e.settle()
	if got := slices.Compact(e.checkedSince(0)); !slices.Equal(got, []string{"one"}) || len(e.files[at("two/a.go")]) > 0 {
		t.Errorf("checked %q, shows %q", got, e.shows())
	}
	b, err := os.ReadFile("ran")
	if err != nil || !strings.Contains(string(b), at("one")+"\n") || strings.Contains(string(b), at("two")) {
		t.Errorf("the go command ran in %q: %v", b, err)
	}
}

// A check of another module that hangs does not stop the others.
func TestLSPWorkspaceWithAHangingCheck(t *testing.T) {
	files := maps.Clone(workspaceFiles)
	files[".golyze.yaml"] = "rules:\n  staticcheck/SA1019: error\n"
	files["three/a.go"] = "package three\n\n// int x;\nimport \"C\"\n"
	module(t, files)
	dir := workingDir(t)
	at := func(name string) string { return filepath.Join(dir, name) }
	put(t, map[string]string{"cc.sh": hangingCC(dir, "")})
	if err := os.Chmod("cc.sh", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CC", at("cc.sh"))
	t.Setenv("CGO_ENABLED", "1")
	t.Setenv("TMPDIR", t.TempDir())
	e := startEditor(t, "", false, dir)
	e.opens(at("three/a.go"), files["three/a.go"])
	e.opens(at("two/a.go"), files["two/a.go"])
	for e.request("golyze/none", nil); len(e.shows()) == 0; {
		e.receive()
	}
	e.saves(at("one/a.go"), "package one\n\nfunc A() {}\n")
	for len(e.shows()) > 0 {
		e.receive()
	}
	if b, _ := os.ReadFile("pids"); len(b) == 0 {
		t.Error("no check hangs, so this test shows nothing")
	}
	e.quit()
}

// An editor that ignores the version of a result shows it where the server puts
// it: the server puts it on the lines of the text that it has heard of last,
// whether the edit arrives before the check ends or after.
func TestLSPEditDuringACheck(t *testing.T) {
	const text = "package a\n\nfunc Same(b bool) bool { return b == true }\n\nfunc Other(b bool) bool { return b == true }\n"
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/S1002: warning\n",
		"a.go":         text,
	})
	dir := workingDir(t)
	path := filepath.Join(dir, "a.go")
	e := startEditor(t, "", false, dir)
	e.opens(path, text)
	e.settle()
	lines := func() []int {
		var out []int
		for _, f := range e.files[path] {
			out = append(out, f.Range.Start.Line+1)
		}
		return out
	}

	saved := text + "\nvar X = 1\n"
	e.edits(path, saved)
	e.request("golyze/none", nil) // the server has read the edit
	put(t, map[string]string{path: saved})
	e.notify("textDocument/didSave", map[string]any{"textDocument": e.document(path)})
	e.request("golyze/none", nil) // and the save, so the check has begun
	now := strings.Replace(saved, "func Same", "// One.\n// Two.\nfunc Same", 1)
	now = strings.Replace(now, "func Other(b bool)", "func Another(b bool)", 1)
	e.edits(path, now)
	e.settle()
	// The one on the changed line waits for the next check.
	if got, want := lines(), []int{5}; !slices.Equal(got, want) {
		t.Errorf("findings on lines %v, want %v", got, want)
	}

	// An undone edit brings it back.
	now = strings.Replace(now, "func Another(b bool)", "func Other(b bool)", 1)
	e.edits(path, now)
	e.settle()
	if got, want := lines(), []int{5, 7}; !slices.Equal(got, want) {
		t.Errorf("after the undo, findings on lines %v, want %v", got, want)
	}

	// An edit that arrives after the result moves it too.
	moved := "// Zero.\n" + now
	e.edits(path, moved)
	e.settle()
	if got, want := lines(), []int{6, 8}; !slices.Equal(got, want) {
		t.Errorf("after an edit above, findings on lines %v, want %v", got, want)
	}

	// Typing on the line of a finding leaves its underline to the editor.
	sent := e.sent[path]
	e.edits(path, strings.Replace(moved, "func Same(b bool)", "func Self(b bool)", 1))
	e.settle()
	if got := e.sent[path]; got != sent {
		t.Errorf("an edit that moves no finding sent them %d times", got-sent)
	}

	// Removing the line of a finding takes its underline away, also when the
	// edit adds a line elsewhere and so keeps the number of lines, and after
	// edits that sent nothing.
	const other = "func Other(b bool) bool { return b == true }\n"
	removed := strings.Replace(moved, other, "", 1)
	added := strings.Replace(moved, other, other+"var N = 1\n", 1)
	rewritten := strings.Replace(added, "func Other", "func Else", 1)
	for name, edits := range map[string][]string{
		"removed":            {removed},
		"removed and added":  {removed + "var Y = 2\n"},
		"added, removed":     {added, strings.Replace(added, other, "", 1)},
		"rewritten, removed": {added, rewritten, strings.Replace(added, other, "", 1)},
		// Which of the empty lines went cannot be told from the texts.
		"emptied, removed": {strings.Replace(moved, other, "\n", 1), removed},
	} {
		e.edits(path, moved)
		e.settle()
		sent := e.sent[path]
		for i, edited := range edits {
			if i == len(edits)-1 && e.sent[path] != sent {
				t.Errorf("%s: the edits before the last one sent the findings %d times", name, e.sent[path]-sent)
			}
			e.edits(path, edited)
			e.settle()
		}
		if got, want := lines(), []int{6}; !slices.Equal(got, want) {
			t.Errorf("%s: findings on lines %v, want %v", name, got, want)
		}
	}

	// Without the edits, the findings are those of the file on disk again.
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
	e.settle()
	if got, want := lines(), []int{3, 5}; !slices.Equal(got, want) {
		t.Errorf("after closing, findings on lines %v, want %v", got, want)
	}
	e.quit()
}

// Editors leave out the byte order mark, so a position on the first line does not
// count it, whether the check read the file on disk or unsaved text.
func TestLSPByteOrderMark(t *testing.T) {
	const text = "package a; func Same(b bool) bool { return b == true }\n"
	const other = "package b; func Same(b bool) bool { return b == true }\n"
	for name, utf8 := range map[string]bool{"utf-16": false, "utf-8": true} {
		t.Run(name, func(t *testing.T) {
			module(t, map[string]string{
				"go.mod":       "module example.com/m\n\ngo 1.27\n",
				".golyze.yaml": "rules:\n  staticcheck/S1002: warning\n",
				"a/a.go":       "\ufeff" + text,
				"b/b.go":       "\ufeff" + other,
			})
			dir := workingDir(t)
			open, closed := filepath.Join(dir, "a/a.go"), filepath.Join(dir, "b/b.go")
			e := startEditor(t, "", utf8, dir)
			want := func(path, text string) {
				t.Helper()
				e.settle()
				start := strings.Index(text, "b == true")
				got := e.files[path]
				if len(got) != 1 || got[0].Range.Start.Character != start || got[0].Range.End.Character != start+len("b == true") {
					t.Errorf("%s: got %+v, want one finding on characters %d to %d", path, got, start, start+len("b == true"))
				}
			}
			e.opens(open, text)
			want(open, text)
			want(closed, other)

			// The check reads unsaved text as the editor has it.
			unsaved := strings.Replace(text, "func Same", "func Other", 1)
			e.edits(open, unsaved)
			e.saves(closed, other)
			want(open, unsaved)
			e.quit()
		})
	}
}

// git stash and git stash pop write a file and put it back. An editor can report both
// writes as one, when a check has read what was there in between.
func TestLSPFilePutBackAfterACheck(t *testing.T) {
	const saved, stashed = "package a\n\nfunc Same(b bool) bool { return b }\n", "package a\n\nfunc Same(b bool) bool { return b == true }\n"
	module(t, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/S1002: warning\n",
		"a.go":         "package a\n",
		"b.go":         "package a\n",
	})
	dir := workingDir(t)
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	e := startEditor(t, "", false, dir)
	e.saves(a, saved)
	e.settle()
	e.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": uri(a)}})
	put(t, map[string]string{a: stashed})
	e.saves(b, "package a\n\nvar X = 1\n")
	e.settle()
	if got := e.files[a]; len(got) != 1 {
		t.Errorf("the check after the stash shows %v, want one finding", got)
	}

	put(t, map[string]string{a: saved})
	e.sees(a)
	e.settle()
	if got := e.files[a]; len(got) != 0 {
		t.Errorf("after the file was put back, the editor shows %v", got)
	}
}
