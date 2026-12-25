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
)

// The rules of the tests: some about one package, one that needs the types of
// another package, and one at shadow. The hint is of a rule of the repository.
var lspFiles = map[string]string{
	"go.mod":      "module example.com/m\n\ngo 1.27\n",
	"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n  staticcheck/S1002: warning\n  perfsprint/faster-alternative: shadow\n  unused/unused-object: error\n  local/no-panic: error\n",
	".golyze/rules/no-panic.yaml": "message: Do not panic.\nhint: |\n  Return an error,\n  or call log.Fatal.\npattern: panic($_)\nexamples:\n" +
		"  invalid: ['func f() { panic(1) }']\n  valid: ['func f() { print(1) }']\n",
	"a/a.go": "package a\n\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n",
	"b/b.go": "package b\n\nimport \"example.com/m/a\"\n\nfunc G() {\n\ta.Load()\n}\n",
	"c/c.go": "package c\n\nimport \"example.com/m/a\"\n\nfunc H() {\n\ta.Load()\n\t/* 日本語𝒳 */ panic(\"日本語\")\n}\n",
	// Nothing is open here.
	"d/d.go": "package d\n\nfunc unused() {}\n",
}

// lspEdits are texts that a file gets one after the other. After a broken one, a
// package does not compile, and golyze run shows less than the editor keeps.
var lspEdits = []struct {
	name, file, text string
	broken           bool
}{
	{"add a finding", "a/a.go", "package a\n\nfunc Load() error { return nil }\n\nfunc F() {\n\tLoad()\n}\n\nfunc Same(b bool) bool { return b == true }\n", false},
	{"break the syntax", "a/a.go", "package a\n\nfunc Load() error { return nil }\n\nfunc broken( {\n\nfunc Same(b bool) bool { return b == true }\n", true},
	{"repair it", "a/a.go", "package a\n\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n", false},
	{"rename a function", "a/a.go", "package a\n\nfunc Read() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n", true},
	{"rename its use in b", "b/b.go", "package b\n\nimport \"example.com/m/a\"\n\nfunc G() {\n\ta.Read()\n}\n", true},
	{"rename its use in c", "c/c.go", "package c\n\nimport \"example.com/m/a\"\n\nfunc H() {\n\ta.Read()\n\t/* 日本語𝒳 */ panic(\"日本語\")\n}\n", false},
	{"add an import", "b/b.go", "package b\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/a\"\n)\n\nfunc G() {\n\ta.Read()\n\tos.Remove(\"x\")\n}\n", false},
	{"put text before a finding", "b/b.go", "package b\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/a\"\n)\n\nfunc G() {\n\t/* é日𝒳 */ a.Read()\n\tos.Remove(\"x\")\n}\n", false},
	{"remove the findings", "b/b.go", "package b\n", false},
}

func TestLSPShowsWhatRunFinds(t *testing.T) {
	for _, utf8 := range []bool{false, true} {
		t.Run(fmt.Sprintf("utf8=%v", utf8), func(t *testing.T) {
			module(t, lspFiles)
			dir := workingDir(t)
			e := startEditor(t, "", utf8, dir)
			at := func(name string) string { return filepath.Join(dir, name) }
			e.opens(at("a/a.go"), lspFiles["a/a.go"])
			e.settle()
			e.wantRun(dir, nil)
			if n := len(e.shows()); n != 5 {
				t.Errorf("%d findings, want 5: %q", n, e.shows())
			}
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
		})
	}
}

// Package a, which b and c import, does not compile. The editor then keeps what
// it showed, moved with the lines, as golyze run would show it for code that
// compiles and has the same lines.
func TestLSPKeepsFindingsOfBrokenPackages(t *testing.T) {
	const a = "package a\n\nfunc Load() error { return nil }\n\nfunc Same(b bool) bool { return b == true }\n\nfunc Other(b bool) bool { return b == true }\n"
	for _, tc := range []struct{ name, file, broken string }{
		{"syntax", "a/a.go", "func broken( {"},
		{"types", "a/a.go", `var broken int = "one"`},
		{"tests", "a/a_test.go", "func broken( {"},
		{"external tests", "a/x_test.go", "func broken( {"},
	} {
		// mnd needs no types, so it runs on the broken packages too.
		for name, rules := range map[string]string{"typed": "", "mnd": "  mnd/argument: warning\n"} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				files := maps.Clone(lspFiles)
				files["a/a.go"] = a
				files["a/a_test.go"] = "package a\n"
				files["a/x_test.go"] = "package a_test\n"
				files["c/c.go"] = strings.Replace(files["c/c.go"], "a.Load()", "a.Load(); print(42)", 1)
				files["golyze.yaml"] += rules
				module(t, files)
				dir := workingDir(t)
				at := func(name string) string { return filepath.Join(dir, name) }
				e := startEditor(t, "", false, dir)
				e.opens(at("a/a.go"), a)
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
				e.wantRun(dir, nil)
				e.quit()
			})
		}
	}
}

// The rules about go.mod run with the packages, and none is analyzed here.
func TestLSPKeepsFindingsOfGoMod(t *testing.T) {
	mod := goMod + "\nreplace example.com/x => ./x\n"
	const code = "package m\n\nfunc F() {}\n"
	module(t, map[string]string{"go.mod": mod, "golyze.yaml": "rules:\n  gomoddirectives/go-mod-directive: error\n", "a.go": code})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "a.go")
	e.opens(path, code)
	e.settle()
	e.wantRun(dir, nil)
	all := e.shows()
	if len(all) != 1 {
		t.Fatalf("shows %q", all)
	}
	e.saves(path, code+"func broken( {\n")
	e.settle()
	if got := e.shows(); !slices.Equal(got, all) {
		t.Errorf("shows %q, want %q", got, all)
	}
	// Removed while nothing is analyzed, its line is gone.
	put(t, map[string]string{"go.mod": goMod})
	e.sees(filepath.Join(dir, "go.mod"))
	e.settle()
	if got := e.shows(); len(got) != 0 {
		t.Errorf("shows %q", got)
	}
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
				e.sees(filepath.Join(dir, edit.file), filepath.Join(dir, "golyze.yaml"))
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
			module(t, map[string]string{"go.mod": goMod, "golyze.yaml": "rules: {}\n", "a.go": "package m\n\n// int f(void) { return 1; }\nimport \"C\"\n\nfunc F() { C.f() }\n"})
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
	for _, name := range []string{"go.mod", "golyze.yaml", "d/d.go"} {
		text := lspFiles[name]
		if name == "golyze.yaml" {
			text = "rules:\n  unused/unused-object: error\n"
		}
		files["mine/"+name], files["theirs/"+name] = text, text
		if name != "golyze.yaml" {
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
		"mine/golyze.yaml":   "rules:\n  staticcheck/S1002: warning\n",
		"mine/sub/go.mod":    goMod,
		"mine/sub/a.go":      "package m\n\nfunc Same(b bool) bool { return b == true }\n\nfunc unused() {}\n",
		"theirs/golyze.yaml": unused,
		"other/go.mod":       goMod,
		"other/a.go":         "package m\n\nfunc unused() {}\n",
		"other/golyze.yaml":  unused,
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
		t.Errorf("shows %q, want the finding of mine/golyze.yaml", got)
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

// An editor can load a file again after it has reported that it changed.
func TestLSPReloads(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "d/d.go")
	e.opens(path, lspFiles["d/d.go"])
	e.settle()
	put(t, map[string]string{"d/d.go": "package d\n"})
	e.sees(path)
	e.settle()
	e.edits(path, "package d\n")
	e.settle()
	e.wantRun(dir, nil)
}

// The go command would list a linked directory that has unsaved text, and golyze
// then apply the golyze.yaml and the Go rules there.
func TestLSPUnsavedBelowALink(t *testing.T) {
	module(t, nil)
	dir := workingDir(t)
	put(t, map[string]string{
		"mine/go.mod":        goMod,
		"mine/golyze.yaml":   "rules:\n  staticcheck/S1002: warning\n",
		"mine/m.go":          "package m\n",
		"theirs/golyze.yaml": "rules:\n  unused/unused-object: error\n",
		"theirs/a.go":        "package a\n",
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

// The check before the close read a text that is gone.
func TestLSPClosesAfterUndo(t *testing.T) {
	module(t, lspFiles)
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	path := filepath.Join(dir, "b/b.go")
	e.opens(path, lspFiles["b/b.go"])
	e.edits(path, lspFiles["b/b.go"]+"\nfunc unusedToo() {}\n")
	e.saves(filepath.Join(dir, "a/a.go"), lspFiles["a/a.go"])
	e.settle()
	e.edits(path, lspFiles["b/b.go"])
	e.notify("textDocument/didClose", map[string]any{"textDocument": e.document(path)})
	e.settle()
	e.wantRun(dir, nil)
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

func TestLSPChecksOnlyWithAConfiguration(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, "a.go": "package m\n\nfunc unused() {}\n", "testdata/golyze.yaml": "rules: {}\n", "testdata/x.go": "package x\n"})
	dir := workingDir(t)
	e := startEditor(t, "", false, dir)
	e.opens(filepath.Join(dir, "a.go"), "package m\n\nfunc unused() {}\n")
	e.settle()
	if want := "golyze checks nothing in " + dir + ": no Go file has a golyze.yaml in its directory or above"; !slices.Contains(e.logged, want) || len(e.files) > 0 {
		t.Errorf("logged %q, want %q; files %q", e.logged, want, keysOf(e.files))
	}
	put(t, map[string]string{"sub/golyze.yaml": "rules:\n  unused/unused-object: error\n", "sub/s.go": "package sub\n\nfunc unused() {}\n"})
	e.sees(filepath.Join(dir, "sub/golyze.yaml"))
	e.settle()
	e.wantRun(dir, nil)
	if len(e.shows()) == 0 {
		t.Error("no findings with a golyze.yaml")
	}
	if err := os.Remove("sub/golyze.yaml"); err != nil {
		t.Fatal(err)
	}
	e.sees(filepath.Join(dir, "sub/golyze.yaml"))
	e.settle()
	if len(e.shows()) > 0 {
		t.Errorf("shows %q without a golyze.yaml", e.shows())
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
		{"golyze.yaml": "rules:\n  unused/unused-object: warning\n  local/no-panic: error\n"},
		{".golyze/rules/no-panic.yaml": strings.Replace(lspFiles[".golyze/rules/no-panic.yaml"], "Do not", "Never", 1)},
	} {
		put(t, change)
		for name := range change {
			e.sees(filepath.Join(dir, name))
		}
		e.settle()
		e.wantRun(dir, nil)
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
	e.opens(path, lspFiles["d/d.go"]+"\n// More.\n")
	e.settle()
	count("opened again", 3)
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
	put(t, map[string]string{"golyze.yaml": "rules:\n  unused/unused-object: error\n  errcheck/unchecked: error\n"})
	for range 2 {
		e.sees(filepath.Join(dir, "golyze.yaml"))
		e.settle()
	}
	if len(e.messages) != 1 || !strings.Contains(e.messages[0], filepath.Join(dir, "golyze.yaml")+":3") {
		t.Errorf("messages %q, want one that names line 3 of golyze.yaml", e.messages)
	}
	if got := e.shows(); !slices.Equal(got, found) {
		t.Errorf("the findings changed to %q", got)
	}
	put(t, map[string]string{"golyze.yaml": lspFiles["golyze.yaml"]})
	e.sees(filepath.Join(dir, "golyze.yaml"))
	e.settle()
	e.wantRun(dir, nil)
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
	if len(e.messages) != 1 || !strings.Contains(e.messages[0], "example.com/m: r: panic: no") || strings.Contains(e.messages[0], "goroutine") {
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
