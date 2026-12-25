package cli

import (
	"bytes"
	"maps"
	"os/exec"
	"strings"
	"testing"
)

// TestRuleTryAndRunNameAMissingType checks that the commands say why a rule
// reports nothing when the type it names does not exist, and that they agree
// on a type of a package that the file does not import.
func TestRuleTryAndRunNameAMissingType(t *testing.T) {
	textFormat(t)
	const ruleFile = ".golyze/rules/r.yaml"
	named := func(typ string) string {
		return "message: '{x}'\nhint: h\npattern: sink($x)\nwhere:\n  x: { implements: " + typ + " }\n"
	}
	module(t, map[string]string{
		"go.mod": goMod, "golyze.yaml": "rules:\n  local/r: error\n", ruleFile: named("example.com/m/i.I"),
		"i/i.go": "package i\n\ntype I interface{ M() }\n",
		"p/p.go": "package p\n\ntype V struct{}\n\nfunc (V) M() {}\n\nfunc sink(any) {}\n\nfunc f(v V) { sink(v) }\n",
	})
	if code, stdout, stderr := run("rule", "try", ruleFile, "p/p.go"); code != 0 || stdout != "p/p.go:9:15: v\n" || stderr != "" {
		t.Errorf("rule try: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := run("run", "./p"); code != 1 || !strings.Contains(stdout, "p/p.go:9:15: v (local/r)") || strings.Contains(stderr, "cannot find") {
		t.Errorf("run: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	put(t, map[string]string{ruleFile: named("example.com/m/i.J")})
	if code, stdout, stderr := run("rule", "try", ruleFile, "p/p.go"); code != 0 || stdout != "local/r matches nothing in p/p.go\n" || !strings.Contains(stderr, "the type example.com/m/i.J, which golyze cannot find") {
		t.Errorf("rule try with a type that does not exist: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, args := range [][]string{{"run", "./p"}, {"run", "./p"}, {"run", "--no-cache", "./p"}} {
		code, stdout, stderr := run(args...)
		if want := "golyze: local/r reports nothing that depends on the type example.com/m/i.J, which golyze cannot find: package example.com/m/i has no type J\n"; code != 0 || !strings.Contains(stderr, want) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, want)
		}
	}
}

// TestTypesInSeveralGolyzes gives a pattern rule to a directory that another
// golyze lints, since it has Go rules of its own.
func TestTypesInSeveralGolyzes(t *testing.T) {
	bin := goRuleModule(t, callRule("println", "at the root"))
	const v = "\n\ntype V struct{}\n\nfunc (V) M() {}\n\nfunc F() { print(V{}) }\n"
	files := map[string]string{
		"golyze.yaml": "rules:\n  local/call: error\n", "main.go": "package main\n\nfunc main() {}\n",
		"broken/b.go":   "package broken\n\ntype B interface{ M(Undefined) }\n",
		"i/i.go":        "package i\n\ntype I interface{ M() }\n",
		"a/golyze.yaml": "rules:\n  local/call: error\n  local/i: error\n  local/j: error\n  local/broken: error\n", "a/a.go": "package a" + v,
	}
	maps.Copy(files, rulesIn(t, "a", callRule("println", "in a")))
	for _, name := range []string{"i.I", "j.J", "broken.B"} {
		rule, _, _ := strings.Cut(name, ".")
		files["a/.golyze/rules/"+rule+".yaml"] = "message: '{x}'\nhint: h\npattern: print($x)\nwhere:\n  x: { implements: example.com/m/" + name + " }\n"
	}
	put(t, files)
	for _, args := range [][]string{{"./..."}, {"./..."}, {"./a"}} {
		cmd := exec.CommandContext(t.Context(), bin, append([]string{"run"}, args...)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		_ = cmd.Run()
		if !strings.Contains(stdout.String(), "a/a.go:7:12: error: V{} (local/i)") {
			t.Errorf("%q: stdout %q", args, &stdout)
		}
		for _, line := range []string{"golyze: local/j reports nothing that depends on the type example.com/m/j.J, which golyze cannot find", "golyze: local/broken reports nothing that depends on the type example.com/m/broken.B, which does not compile"} {
			if n := strings.Count(stderr.String(), line); n != 1 {
				t.Errorf("%q: says %d times %q, want once:\n%s", args, n, line, &stderr)
			}
		}
	}
}
