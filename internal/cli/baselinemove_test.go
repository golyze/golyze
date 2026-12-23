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
	return "golyze baseline move '" + dir + ":" + old + ":errcheck/unchecked-error' '" + dir + ":" + now + ":errcheck/unchecked-error'"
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
	const src = "package db\n\nimport \"os\"\n\ntype Client struct{}\n\nfunc (c *Client) Close() {\n\tos.Remove(\"a\")\n\tos.Remove(\"b\")\n}\n\nfunc Open() {\n\tos.Remove(\"c\")\n}\n"
	module(t, map[string]string{"go.mod": goMod, "db/a.go": src})
	record(t, 0, "recorded 3 findings in FILE\n")
	put(t, map[string]string{"db/a.go": strings.NewReplacer(") Close()", ") Shutdown()", "Open()", "Dial()").Replace(src)})
	hints := gone("db", "(*Client).Close", "(*Client).Shutdown") + gone("db", "Open", "Dial")
	wantRun(t, "renamed", 1, "db/a.go:8 errcheck/unchecked-error\ndb/a.go:9 errcheck/unchecked-error\ndb/a.go:13 errcheck/unchecked-error\n"+hints)
	// Standard output is for the findings alone.
	for _, args := range [][]string{{"--format", "json"}, {"--fix", "--diff"}} {
		if _, stdout, stderr := run(append([]string{"run"}, args...)...); strings.Contains(stdout, "is gone") || !strings.Contains(stderr, hints) {
			t.Errorf("%q: stdout %q, stderr %q", args, stdout, stderr)
		}
	}
	for _, old := range []string{"(*Client).Close", "Open"} {
		now := map[string]string{"(*Client).Close": "(*Client).Shutdown", "Open": "Dial"}[old]
		code, stdout, stderr := paste(t, moveCommand("db", old, now))
		if code != 0 || !strings.Contains(stdout, " to db:"+now+":errcheck/unchecked-error in .golyze/approvals/") {
			t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
	}
	wantRun(t, "moved", 0, "0 findings (3 in the baseline not shown)\n")
	put(t, map[string]string{"db/a.go": strings.NewReplacer(") Close()", ") Shutdown()", "Open() {", "Dial() {\n\tos.Remove(\"d\")").Replace(src)})
	wantRun(t, "one more", 1, "db/a.go:13 errcheck/unchecked-error\ndb/a.go:14 errcheck/unchecked-error\n2 findings (2 in the baseline not shown)\n")
}

func TestBaselineMoveToAnotherPackage(t *testing.T) {
	textFormat(t)
	module(t, map[string]string{"go.mod": goMod, "a/a.go": strings.Replace(removeAB, "package m", "package a", 1), "b/b.go": "package b\n"})
	record(t, 0, "recorded 3 findings in FILE\n")
	const a, b = "a:A:errcheck/unchecked-error", "b:A:errcheck/unchecked-error"
	refused := func(want string, args ...string) {
		t.Helper()
		before := tree(t)
		code, stdout, stderr := run(append([]string{"baseline", "move"}, args...)...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, want) || len(tree(t)) != len(before) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, want)
		}
	}
	refused("A is still in a", a, b)
	refused("different rules", a, "b:A:gosec/G104")
	refused("has nothing for", "a:C:errcheck/unchecked-error", b)
	refused("is no entry", "A", b)
	refused("usage: golyze baseline move", a)
	put(t, map[string]string{"a/a.go": "package a\n\nimport \"os\"\n\nfunc B() {\n\tos.Remove(\"c\")\n}\n"})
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
	wantRun(t, "moved code", 1, "b/b.go:6 errcheck/unchecked-error\nb/b.go:7 errcheck/unchecked-error\n2 findings (1 in the baseline not shown)\n")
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
