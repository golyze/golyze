package cli

import (
	"maps"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const (
	goModWithComment = "module example.com/m //golyze:ignore modernize/any why\n\ngo 1.27\n"
	goModProblem     = "go.mod:1:22: "
)

// Other golyzes lint all packages of the module, and none lints its go.mod.
func TestRunFindsACommentInGoModWhenOtherGolyzesLintThePackages(t *testing.T) {
	bin := goRuleModule(t, fixRules)
	files := map[string]string{
		"go.mod": goModWithComment, ".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a/a.go": "package a\n", "a/.golyze.yaml": "rules:\n  local/r: error\n",
	}
	maps.Copy(files, rulesIn(t, "a", fixRules))
	put(t, files)
	if err := os.Remove("main.go"); err != nil {
		t.Fatal(err)
	}
	// The second run takes the result of the first.
	for range 2 {
		out, _ := exec.Command(bin, "run", "--format", "text").CombinedOutput()
		if !strings.Contains(string(out), goModProblem) {
			t.Errorf("got:\n%s", out)
		}
	}
}

func TestRunComparesACommentInGoModWithTheBaseline(t *testing.T) {
	repository(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": "rules:\n  modernize/any: error\n",
		"a.go": "package m\n\nvar X interface{}\n",
	})
	update := func() {
		t.Helper()
		if code, stdout, stderr := run("baseline", "update"); code != 0 {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
	}
	update()
	put(t, map[string]string{"go.mod": goModWithComment})
	code, stdout, stderr := run("run")
	if code != 1 || !strings.Contains(stdout, goModProblem) {
		t.Errorf("not in the record: exit %d, got:\n%s%s", code, stdout, stderr)
	}
	commitAll(t)
	update()
	for _, args := range [][]string{{"run"}, {"run", "a.go"}} {
		if code, stdout, stderr := run(args...); code != 0 || strings.Contains(stdout+stderr, "gone") {
			t.Errorf("%v with it in the record: exit %d, got:\n%s%s", args, code, stdout, stderr)
		}
	}
}
