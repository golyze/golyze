package cli

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// gone is what golyze run prints when a declaration with a recorded unchecked
// error may have become another one.
func gone(dir, old, now string) string {
	return old + " is gone from " + dir + ". If it is " + now + " now, run: " + moveCommand(dir, old, now) + "\n"
}

func moveCommand(dir, old, now string) string {
	return "golyze baseline move '" + dir + ":" + old + ":govet/unusedresult' '" + dir + ":" + now + ":govet/unusedresult'"
}

// paste runs a command that golyze printed in a shell.
func paste(t *testing.T, command string) (code int, stdout, stderr string) {
	t.Helper()
	const list = `golyze() { printf '%s\n' "$@"; }; `
	out, err := exec.Command("sh", "-c", list+command).Output()
	if err != nil {
		t.Fatalf("sh -c %q: %v", command, err)
	}
	return run(strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")...)
}

func TestBaselineMoveOfARenamedMethod(t *testing.T) {
	textFormat(t)
	const src = "package db\n\nimport \"errors\"\n\ntype Client struct{}\n\nfunc (c *Client) Close() {\n\terrors.New(\"a\")\n\terrors.New(\"b\")\n}\n\nfunc Open() {\n\terrors.New(\"c\")\n}\n"
	module(t, map[string]string{"go.mod": goMod, "db/a.go": src})
	record(t, 0, "recorded 3 findings in FILE\n")
	put(t, map[string]string{"db/a.go": strings.NewReplacer(") Close()", ") Shutdown()", "Open()", "Dial()").Replace(src)})
	hints := gone("db", "(*Client).Close", "(*Client).Shutdown") + gone("db", "Open", "Dial")
	wantRun(t, "renamed", 1, "db/a.go:8 govet/unusedresult\ndb/a.go:9 govet/unusedresult\ndb/a.go:13 govet/unusedresult\n"+hints)
	// Standard output is for the findings alone.
	for _, args := range [][]string{{"--format", "json"}, {"--fix", "--diff"}} {
		if _, stdout, stderr := run(append([]string{"run"}, args...)...); strings.Contains(stdout, "is gone") || !strings.Contains(stderr, hints) {
			t.Errorf("%q: stdout %q, stderr %q", args, stdout, stderr)
		}
	}
	for _, old := range []string{"(*Client).Close", "Open"} {
		now := map[string]string{"(*Client).Close": "(*Client).Shutdown", "Open": "Dial"}[old]
		code, stdout, stderr := paste(t, moveCommand("db", old, now))
		if code != 0 || !strings.Contains(stdout, " to db:"+now+":govet/unusedresult in .golyze/approvals/") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	}
	wantRun(t, "moved", 0, "0 findings (3 in the baseline not shown)\n")
	put(t, map[string]string{"db/a.go": strings.NewReplacer(") Close()", ") Shutdown()", "Open() {", "Dial() {\n\terrors.New(\"d\")").Replace(src)})
	wantRun(t, "one more", 1, "db/a.go:13 govet/unusedresult\ndb/a.go:14 govet/unusedresult\n2 findings (2 in the baseline not shown)\n")
}

func TestBaselineMoveToAnotherPackage(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a/a.go": strings.Replace(removeAB, "package m", "package a", 1), "b/b.go": "package b\n"})
	record(t, 0, "recorded 3 findings in FILE\n")
	const a, b = "a:A:govet/unusedresult", "b:A:govet/unusedresult"
	refused := func(want string, args ...string) {
		t.Helper()
		before := tree(t)
		code, stdout, stderr := run(append([]string{"baseline", "move"}, args...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, want) || len(tree(t)) != len(before) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, want)
		}
	}
	refused("A is still in a", a, b)
	refused("different rules", a, "b:A:govet/printf")
	refused("has nothing for", "a:C:govet/unusedresult", b)
	refused("is no entry", "A", b)
	refused("usage: golyze baseline move", a)
	put(t, map[string]string{"a/a.go": "package a\n\nimport \"errors\"\n\nfunc B() {\n\terrors.New(\"c\")\n}\n"})
	refused("there is no A in b", a, b)
	put(t, map[string]string{"b/b.go": strings.Replace(removeA, "package m", "package b", 1)})
	// A build that has the old declaration can have its violations too.
	put(t, map[string]string{"a/a_plan9.go": "package a\n\nfunc A() {}\n"})
	refused("A is still in a", a, b)
	put(t, map[string]string{"a/a_plan9.go": "package a\n\nfunc {\n"})
	refused("a_plan9.go does not parse", a, b)
	put(t, map[string]string{"a/a_plan9.go": "package a\n", "a/x\nrun y_plan9.go": "package a\n\nfunc {\n"})
	refused(`x\nrun y_plan9.go does not parse`, a, b)
	if err := os.Remove("a/x\nrun y_plan9.go"); err != nil {
		t.Fatal(err)
	}
	put(t, map[string]string{"a/a_plan9.go": "package a\n"})
	wantRun(t, "moved code", 1, "b/b.go:6 govet/unusedresult\nb/b.go:7 govet/unusedresult\n2 findings (1 in the baseline not shown)\n")
	t.Chdir("b") // entries are from the module's root all the same
	if code, stdout, stderr := run("baseline", "move", a, b); code != 0 || !strings.HasPrefix(stdout, "moved 2 findings to "+b+" in ../.golyze/approvals/") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	t.Chdir("..")
	wantRun(t, "recorded there", 0, "0 findings (3 in the baseline not shown)\n")
	refused("has nothing for", a, b)
}

func TestBaselineMoveInAWorkspace(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.work": "go 1.25\n\nuse (\n\t./x\n\t\"./y's\"\n)\n",
		"x/go.mod": "module example.com/x\n\ngo 1.25\n", "x/x.go": "package x\n",
		"y's/go.mod": "module example.com/y\n\ngo 1.25\n", "y's/y.go": strings.Replace(removeA, "package m", "package y", 1)})
	if code, _, stderr := run("baseline", "move", "a:F:l/c", "a:G:l/c"); code != 2 || !strings.Contains(stderr, "there is no go.mod in ") {
		t.Errorf("above the modules: exit %d, stderr %q", code, stderr)
	}
	t.Chdir("x")
	if code, stdout, stderr := run("baseline", "record", "../y's"); code != 0 || !strings.HasPrefix(stdout, "recorded 2 findings in ../y's/.golyze/") {
		t.Fatalf("record: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{"../y's/y.go": strings.NewReplacer("package m", "package y", "A()", "Z()").Replace(removeA)})
	_, stdout, _ := run("run", "../y's")
	want := `run: (cd '../y'\''s' && ` + moveCommand(".", "A", "Z") + ")\n"
	if !strings.Contains(stdout, want) {
		t.Errorf("no %q in %q", want, stdout)
	}
}

// withFormat adds a second rule about a format that does not fit.
const withFormat = "extends: [golyze:recommended]\nrules:\n" + noGuards + "  staticcheck/SA5009: error\n"

// One command moves every rule of a renamed function, and one with a rule that
// rule alone.
func TestBaselineMoveOfEveryRule(t *testing.T) {
	textFormat(t)
	const src = "package m\n\nimport \"fmt\"\n\nfunc F() {\n\tfmt.Printf(\"%d\", \"s\")\n}\n"
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": withFormat, "a.go": src})
	record(t, 0, "recorded 2 findings in FILE\n")
	renamed := strings.Replace(src, "F()", "G()", 1)
	put(t, map[string]string{"a.go": renamed})
	const command = "golyze baseline move '.:F' '.:G'"
	if code, stdout, _ := run("run"); code != 1 || !strings.Contains(stdout, "F is gone from .. If it is G now, run: "+command+"\n") || strings.Count(stdout, "baseline move") != 1 {
		t.Errorf("exit %d, stdout %q", code, stdout)
	}
	refused := func(want string, args ...string) {
		t.Helper()
		if code, _, stderr := run(append([]string{"baseline", "move"}, args...)...); code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("%q: exit %d, stderr %q, want %q", args, code, stderr, want)
		}
	}
	refused("only one of the entries has a rule", ".:F", ".:G:govet/printf")
	refused(`the baseline has nothing for ".:H"`, ".:H", ".:G")
	put(t, map[string]string{"a.go": src})
	refused("F is still in .", ".:F", ".:G")
	put(t, map[string]string{"a.go": renamed})
	code, stdout, stderr := paste(t, command)
	if code != 0 || !strings.HasPrefix(stdout, "moved 2 findings to .:G in .golyze/approvals/") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantRun(t, "moved", 0, "0 findings (2 in the baseline not shown)\n")

	put(t, map[string]string{"a.go": strings.Replace(src, "F()", "H()", 1)})
	code, stdout, stderr = run("baseline", "move", ".:G:govet/printf", ".:H:govet/printf")
	if code != 0 || !strings.HasPrefix(stdout, "moved 1 finding to .:H:govet/printf in ") {
		t.Errorf("one rule: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if _, stdout, _ := run("run"); !strings.Contains(stdout, "golyze baseline move '.:G:staticcheck/SA5009' '.:H:staticcheck/SA5009'\n") {
		t.Errorf("the other rule is left: %q", stdout)
	}
}

// A function split over two packages: the rules that stayed agree, and a move of
// the whole declaration would take the others with them.
func TestBaselineMoveOfASplitDeclaration(t *testing.T) {
	textFormat(t)
	const (
		printf = "\tfmt.Printf(\"%d\", \"s\")\n"
		assign = "\tx := 1\n\tx = x\n\tfmt.Println(x)\n"
	)
	source := func(pkg, name, body string) string {
		return "package " + pkg + "\n\nimport \"fmt\"\n\nfunc " + name + "() {\n" + body + "}\n"
	}
	module(t, map[string]string{"go.mod": goMod, "golyze.yaml": withFormat, "p/a.go": source("p", "F", printf+assign), "q/h.go": "package q\n"})
	record(t, 0, "recorded 4 findings in FILE\n")
	put(t, map[string]string{"p/a.go": source("p", "G", printf), "q/h.go": source("q", "H", assign)})
	stayed, left := []string{"govet/printf", "staticcheck/SA5009"}, []string{"govet/assign", "staticcheck/SA4018"}
	var suggested []string
	for _, rule := range stayed {
		suggested = append(suggested, "golyze baseline move 'p:F:"+rule+"' 'p:G:"+rule+"'")
	}
	for _, args := range [][]string{{"run"}, {"run", "p/a.go"}} {
		_, stdout, _ := run(args...)
		if strings.Count(stdout, "baseline move") != len(suggested) || !strings.Contains(stdout, suggested[0]+"\n") || !strings.Contains(stdout, suggested[1]+"\n") {
			t.Errorf("%q: stdout %q", args, stdout)
		}
	}
	for _, command := range suggested {
		if code, stdout, stderr := paste(t, command); code != 0 {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", command, code, stdout, stderr)
		}
	}
	// What golyze showed no destination for is where it was.
	for _, rule := range left {
		if code, stdout, stderr := run("baseline", "move", "p:F:"+rule, "q:H:"+rule); code != 0 {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", rule, code, stdout, stderr)
		}
	}
	wantRun(t, "moved", 0, "0 findings (4 in the baseline not shown)\n")
}
