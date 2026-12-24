package cli

import (
	"strings"
	"testing"
)

// TestTemplatePathOfConfiguration checks that the header template is found
// from its golyze.yaml, wherever golyze starts, and only in the repository.
func TestTemplatePathOfConfiguration(t *testing.T) {
	const config = "rules:\n  goheader/header-mismatch:\n    level: error\n    options:\n      template-path: "
	module(t, map[string]string{
		"header.txt":           "Copyright Other\n",
		"repo/.git/HEAD":       "ref: refs/heads/main\n",
		"repo/go.mod":          "module example.com/m\n\ngo 1.25\n",
		"repo/golyze.yaml":     config + "header.txt\n",
		"repo/header.txt":      "Copyright Example\n",
		"repo/sub/header.txt":  "Copyright Other\n",
		"repo/sub/a.go":        "// Copyright Example\n\npackage sub\n",
		"repo/sub/b/b.go":      "// Copyright Other\n\npackage b\n",
		"repo/out/golyze.yaml": config + "../../header.txt\n",
		"repo/out/o.go":        "// Copyright Example\n\npackage out\n",
	})
	t.Chdir("repo/sub")
	code, stdout, stderr := run("run", "./...")
	if code != 1 || strings.Count(stdout, "goheader/header-mismatch") != 1 || !strings.HasPrefix(stdout, "b/b.go:1:") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	t.Chdir("../out")
	code, stdout, stderr = run("run", "./...")
	if code != 2 || stdout != "" || !strings.Contains(stderr, `the option "template-path" cannot name`) || strings.Contains(stderr, "Copyright") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}
