package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wadackel/golt/internal/config"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestPatternRule runs a pattern rule with options from golt.yaml, through
// the cache, and checks that a change to the rule file reaches the result.
func TestPatternRule(t *testing.T) {
	dir := t.TempDir()
	rule := `options:
  functions: { type: "[]string", default: [time.Now] }
message: "Do not call {f}."
hint: Use the clock.
pattern: $f($*_)
where:
  f: { object: { in: $options.functions } }
`
	writeTree(t, dir, map[string]string{
		"go.mod":                   "module example.com/m\n\ngo 1.27\n",
		"golt.yaml":                "rules:\n  local/no-call:\n    level: error\n    options: { functions: [os.Getenv] }\n",
		"m.go":                     "package m\n\nimport (\n\t\"os\"\n\t\"time\"\n)\n\nvar _ = time.Now()\nvar _ = os.Getenv(\"X\")\n",
		".golt/rules/no-call.yaml": rule,
	})
	cache := t.TempDir()
	run := func() []string {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golt.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cache})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, is := range res.Issues {
			out = append(out, is.Text+" | "+is.Hint)
		}
		return out
	}
	want := "Do not call os.Getenv. | Use the clock."
	for range 2 {
		if got := run(); len(got) != 1 || got[0] != want {
			t.Fatalf("got %q, want [%q]", got, want)
		}
	}
	writeTree(t, dir, map[string]string{".golt/rules/no-call.yaml": strings.Replace(rule, "Use the clock.", "Use a fake.", 1)})
	if got := run(); len(got) != 1 || got[0] != "Do not call os.Getenv. | Use a fake." {
		t.Fatalf("after editing the rule: got %q", got)
	}
}
