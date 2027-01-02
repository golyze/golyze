package cli

import (
	"strings"
	"testing"
)

// The run on the code before a change takes from the cache what the run on the working
// tree has found of the packages that are as they were.
func TestRunChangedComputesAPackageOnce(t *testing.T) {
	module(t, map[string]string{"go.mod": goMod, ".golyze.yaml": "rules:\n  modernize/any: error\n", "a/a.go": "package a\n\nvar X interface{}\n", "b/b.go": "package b\n"})
	git(t, "init", "-q")
	commitAll(t)
	put(t, map[string]string{"b/b.go": "package b\n\nvar Y interface{}\n"})
	t.Setenv("GOLYZE_DEBUG_CACHE", "1")
	code, stdout, stderr := run("run", "--new=HEAD", "-v")
	if code != 1 || !strings.Contains(stdout, "1 new since HEAD (1 existing not shown)") {
		t.Errorf("exit %d:\n%s", code, stdout)
	}
	if a, b := strings.Count(stderr, "miss example.com/m/a:"), strings.Count(stderr, "miss example.com/m/b:"); a != 1 || b != 2 {
		t.Errorf("a was computed %d times and b %d times:\n%s", a, b, stderr)
	}
}
