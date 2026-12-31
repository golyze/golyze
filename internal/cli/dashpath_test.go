package cli

import (
	"strings"
	"testing"
)

// Without "./" in front, a command that golyze names takes such a path for a flag.
func TestCommandsWithAPathThatStartsWithADash(t *testing.T) {
	initGit(t, map[string]string{"-tools/go.mod": goMod, "-tools/t.go": "package m\n"})
	wantInit(t, 0, "\n  (cd './-tools' && golyze run)\n", "\n  (cd './-tools' && golyze baseline update)\n")
	if code, _, stderr := run("run"); code != 2 || !strings.Contains(stderr, "run: (cd './-tools' && golyze run)\n") {
		t.Errorf("golyze run above the module: exit %d\n%s", code, stderr)
	}

	const config = "rules:\n  govet/unusedresult: error\n"
	// go builds a package below such a directory, but none in it.
	initGit(t, map[string]string{"go.mod": goMod, ".golyze.yaml": config, "-d/sub/a.go": removeA + "\nfunc Any(v interface{}) {}\n", ".gitignore": "local.go\n"})
	commitAll(t)
	if code, stdout, stderr := run("baseline", "update"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
	}
	commitAll(t)

	put(t, map[string]string{"-d/sub/local.go": strings.Replace(removeA, "func A", "func Local", 1)})
	const list = "golyze run ./-d/sub/local.go"
	if _, stdout, stderr := run("run", "--new=HEAD"); !strings.Contains(stdout, ": see "+list+"\n") {
		t.Errorf("no %q in\n%s%s", list, stdout, stderr)
	}
	follow(t, list)

	// The change turns on a rule with a finding in old code.
	put(t, map[string]string{".golyze.yaml": config + "  modernize/any: error\n"})
	const update = "golyze baseline update ./-d/sub/a.go"
	if _, stdout, stderr := run("run", "--new=HEAD", "--", "-d/sub/a.go"); !strings.Contains(stdout, " until "+update+" records it\n") {
		t.Errorf("no %q in\n%s%s", update, stdout, stderr)
	}
	follow(t, update)
	wantRun(t, "after the update", 0, "0 findings (3 in the baseline not shown)\n", "--", "-d/sub/a.go")

	const fixed = "golyze baseline update './-d/sub/a.go'"
	if _, stdout, stderr := run("run", "--fix", "--recorded", "--", "-d/sub/a.go"); !strings.Contains(stdout, " run: "+fixed+"\n") {
		t.Errorf("no %q in\n%s%s", fixed, stdout, stderr)
	}
	follow(t, fixed)
	wantRun(t, "after the fix", 0, "0 findings (2 in the baseline not shown)\n", "--", "-d/sub/a.go")
}
