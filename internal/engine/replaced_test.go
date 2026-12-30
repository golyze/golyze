package engine

import (
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
)

// Two branches differ in a package that others import. The results of the importers for
// one stay in the cache while those for the other are used.
func TestSwitchingBackComputesNothing(t *testing.T) {
	dir := t.TempDir()
	branches := []string{
		"package lib\n\nfunc F() int { return 1 }\n",
		"package lib\n\n// Deprecated: use another.\nfunc F() (int, error) { return 1, nil }\n",
		"package lib\n\n// Deprecated: do not.\nfunc F() string { return \"\" }\n",
	}
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA1019: error\n",
		"lib/lib.go":   branches[0],
		"a/a.go":       "package a\n\nimport \"example.com/m/lib\"\n\nvar X = one(lib.F())\n\nfunc one(...any) int { return 1 }\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/a\"\n\nvar Y = a.X\n",
	})
	cache, run := t.TempDir(), loggedRun(t, dir)
	t.Setenv("GOLYZE_DEBUG_CACHE", "1") // names what is computed
	seen := map[int]bool{}
	for step, branch := range []int{0, 1, 0, 1, 2, 0, 1, 2, 2, 1} {
		// The space at the end leaves no answer for the whole run.
		writeTree(t, dir, map[string]string{"lib/lib.go": branches[branch], "b/b.go": "package b\n\nimport \"example.com/m/a\"\n\nvar Y = a.X\n" + strings.Repeat("\n", step)})
		_, log := cachetest.Check(t, "", cache, run)
		if computed := strings.Contains(log, "miss example.com/m/a:") || strings.Contains(log, "computed again example.com/m/a:"); computed == seen[branch] {
			t.Errorf("step %d, branch %d: a is computed = %v:\n%s", step, branch, computed, log)
		}
		seen[branch] = true
	}
}
