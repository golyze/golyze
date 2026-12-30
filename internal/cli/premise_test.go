package cli

import (
	"os"
	"strings"
	"testing"
)

const calledParam = "package m\n\nfunc F(x interface{}) { println(x) }\n"

func TestRunNotNeeded(t *testing.T) {
	const line = "local/r is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from .golyze.yaml:3\n"
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "a.go": calledParam,
		".golyze.yaml": "rules:\n  modernize/any: warning\n  local/r: { level: error, premise: { go: \"<1.22\" } }\n",
		rulesFile:      noCalls("r", "println"),
	})
	_, plain, stderr := run("run", "--format", "text")
	if stderr != line || strings.Contains(plain, "local/r") {
		t.Errorf("text: %q, stderr %q", plain, stderr)
	}
	for args, code := range map[string]int{"": 0, "--deny-warnings": 1, "--fix --diff": 0} {
		got, _, stderr := run(append([]string{"run"}, strings.Fields(args)...)...)
		if got != code || stderr != line {
			t.Errorf("%s: exit %d, want %d, stderr %q", args, got, code, stderr)
		}
	}
	if _, stdout, _ := run("run", "--format", "json"); !strings.Contains(stdout, `"NotNeeded":[{"Rule":"local/r"`) {
		t.Errorf("json: %s", stdout)
	}
	want := "    premise: go <1.22  (does not hold: go.mod has 1.24)\n"
	if _, stdout, stderr := run("config", "show", "a.go"); !strings.Contains(stdout, want) {
		t.Errorf("config show: %s%s", stdout, stderr)
	}
	if err := os.WriteFile("go.mod", []byte("module example.com/m\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := run("run", "--format", "json"); code != 1 || stderr != "" || strings.Contains(stdout, `"NotNeeded":`) {
		t.Errorf("go 1.21: exit %d, %s%s", code, stdout, stderr)
	}
}

// --new judges both sides by the go.mod of now.
func TestRunChangedNotNeeded(t *testing.T) {
	gomod := func(version string) string { return "module example.com/m\n\ngo " + version + "\n" }
	module(t, map[string]string{
		"go.mod": gomod("1.21"), "a.go": calledParam,
		"b.go":         "package m\n\nimport \"os\"\n\nfunc G() { os.Remove(\"x\") }\n",
		".golyze.yaml": "rules:\n  local/r: { level: error, premise: { go: \"<1.22\" } }\n  local/s: error\n",
		rulesFile:      rulesOf(callsRule{Name: "r", Func: "println", Message: "no println"}, callsRule{Name: "s", Func: "os.Remove", Message: "no os.Remove"}),
	})
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	check := func(version, line, existing string, notNeeded bool) {
		t.Helper()
		put(t, map[string]string{"go.mod": gomod(version)})
		code, stdout, stderr := run("run", "--new=HEAD", "--format", "text", "a.go", "b.go")
		want := line + "0 new since HEAD (" + existing + " existing not shown)\n"
		if code != 0 || stdout != want || strings.HasPrefix(stderr, "local/r is no longer needed") != notNeeded {
			t.Errorf("go %s: exit %d, %s%s", version, code, stdout, stderr)
		}
	}
	check("1.24", "", "1", true)
	// The code before the change is as cached, and its premise holds now.
	check("1.20", "", "2", false)
	// The premise starts to hold with the change.
	git(t, "commit", "-q", "-a", "-m", "old go")
	git(t, "switch", "-q", "-c", "raised")
	put(t, map[string]string{"go.mod": gomod("1.24")})
	git(t, "commit", "-q", "-a", "-m", "new go")
	check("1.21", checksMore+inOld("1 finding", "local/r 1", "golyze baseline update a.go b.go"), "2", false)
}

// A module that the change splits off has its own go line for both sides.
func TestRunChangedNotNeededInANewModule(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "sub/a.go": calledParam,
		"go.work":      "go 1.24\n\nuse .\n",
		".golyze.yaml": "rules:\n  local/r: { level: error, premise: { go: \"<1.22\" } }\n",
		rulesFile:      noCalls("r", "println"),
	})
	ownGit(t)
	t.Setenv("GOWORK", "")
	git(t, "init", "-q", "-b", "main")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	put(t, map[string]string{
		"sub/go.mod": "module example.com/m/sub\n\ngo 1.21\n",
		"go.work":    "go 1.24\n\nuse (\n\t.\n\t./sub\n)\n",
	})
	code, stdout, stderr := run("run", "--new=HEAD", "--format", "text", "./sub/...")
	if code != 0 || stdout != checksMore+inOld("1 finding", "local/r 1", "(cd 'sub' && golyze baseline update)")+"0 new since HEAD (1 existing not shown)\n" {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
}
