package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every command that takes targets takes internal/... for the directory, and not
// for the packages of the standard library.
func TestTargetsArePathsInEveryCommand(t *testing.T) {
	const fixed = "package net\n\nfunc F(x any) {}\n"
	violation := strings.Replace(fixed, "any", "interface{}", 1)
	const finding = "net/n.go:3:10: " + anyText + " (modernize/any)\n"
	files := map[string]string{
		"go.mod":           "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml":      "rules:\n  modernize/any: error\n",
		"net/n.go":         violation,
		"internal/db/d.go": strings.Replace(violation, "package net", "package db", 1),
	}
	t.Run("run", func(t *testing.T) {
		textModule(t, files)
		wantFixRun(t, "net/...", 1, finding+"1 finding can be fixed with --fix\n", "")
		wantFixRun(t, "net", 1, finding+"1 finding can be fixed with --fix\n", "")
	})
	t.Run("run --fix", func(t *testing.T) {
		textModule(t, files)
		code, stdout, stderr := run("run", "--fix", "net/...")
		if code != 0 || stderr != "" {
			t.Errorf("exit %d\n%s%s", code, stdout, stderr)
		}
		wantFiles(t, map[string]string{"net/n.go": fixed, "internal/db/d.go": files["internal/db/d.go"]})
	})
	t.Run("run --new", func(t *testing.T) {
		ownGit(t)
		textModule(t, map[string]string{"go.mod": files["go.mod"], "golyze.yaml": files["golyze.yaml"]})
		git(t, "init", "-q", "-b", "main")
		git(t, "add", "-A")
		git(t, "commit", "-q", "-m", "base")
		put(t, files)
		wantFixRun(t, "--new=HEAD net/...", 1, finding+"1 new since HEAD (0 existing not shown)\n", "")
		wantFixRun(t, "--new=HEAD internal/db net", 1, "internal/db/d.go:3:10: "+anyText+" (modernize/any)\n"+finding+"2 new since HEAD (0 existing not shown)\n", "")
	})
	t.Run("baseline record", func(t *testing.T) {
		textModule(t, files)
		if code, stdout, stderr := run("baseline", "record", "net/..."); code != 0 || !strings.HasPrefix(stdout, "recorded 1 finding") {
			t.Fatalf("exit %d\n%s%s", code, stdout, stderr)
		}
		recorded, err := filepath.Glob(".golyze/approvals/*.yaml")
		if err != nil || len(recorded) != 1 {
			t.Fatalf("approval files %q, %v", recorded, err)
		}
		text, err := os.ReadFile(recorded[0])
		if err != nil || !strings.Contains(string(text), "net:F:modernize/any") || strings.Contains(string(text), "internal/db") {
			t.Errorf("%v\n%s", err, text)
		}
	})
}
