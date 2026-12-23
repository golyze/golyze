package cli

import (
	"os"
	"strings"
	"testing"
)

func TestRunNotNeeded(t *testing.T) {
	const line = "local/r is no longer needed: it applies to go <1.22, and go.mod has 1.24. Remove it from golyze.yaml:3\n"
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.24\n", "a.go": anyParam,
		"golyze.yaml":          "rules:\n  modernize/any: warn\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: interface{}\npremise:\n  go: \"<1.22\"\n",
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

func TestRunChangedNotNeeded(t *testing.T) {
	module(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n", "a.go": anyParam,
		"golyze.yaml":          "rules:\n  local/r: error\n",
		".golyze/rules/r.yaml": "message: m\nhint: h\npattern: interface{}\npremise:\n  go: \"<1.22\"\n",
	})
	ownGit(t)
	git(t, "init", "-q", "-b", "main")
	git(t, "add", "-A")
	git(t, "commit", "-q", "-m", "base")
	if err := os.WriteFile("go.mod", []byte("module example.com/m\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run("run", "--changed=HEAD", "--format", "text", "a.go")
	if code != 0 || !strings.HasPrefix(stdout, "0 new since HEAD") || !strings.HasPrefix(stderr, "local/r is no longer needed") {
		t.Errorf("exit %d, %s%s", code, stdout, stderr)
	}
}
