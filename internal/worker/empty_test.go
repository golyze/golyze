package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The binary matches its rules to the modules by position, so another order
// is another binary.
func TestModuleOrderChangesTheBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	var dirs []string
	for _, name := range []string{"x", "y"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string]string{
			"go.mod":   "module example.com/" + name + "\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
			"go.sum":   string(sum),
			"rules.go": "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers []*analysis.Analyzer\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		dirs = append(dirs, dir)
	}
	cache := t.TempDir()
	build := func(dirs ...string) string {
		t.Helper()
		bin, err := Build(Options{CacheDir: cache, RuleDirs: dirs, SourceDir: src, BuildID: "test"})
		if err != nil {
			t.Fatal(err)
		}
		return bin
	}
	if build(dirs[0], dirs[1]) == build(dirs[1], dirs[0]) {
		t.Error("the two orders share a binary")
	}
}

// TestEmptyAnalyzers runs a golyze built with a rule module that lists no
// analyzer. It must know that it has the rules: taking itself for one
// without them, it would build another golyze and run it, without end.
func TestEmptyAnalyzers(t *testing.T) {
	if testing.Short() {
		t.Skip("builds golyze")
	}
	src, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile(filepath.Join(src, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	mod := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(mod, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	write(".golyze.yaml", "rules:\n  local/r: error\n")
	write("main.go", "package main\n\nfunc main() {}\n")
	write(".golyze/rules/go.mod", "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n")
	write(".golyze/rules/go.sum", string(sum))
	write(".golyze/rules/rules.go", "package rules\n\nimport \"golang.org/x/tools/go/analysis\"\n\nvar Analyzers []*analysis.Analyzer\n")
	bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{filepath.Join(mod, ".golyze", "rules")}, SourceDir: src, BuildID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "run", "-no-cache")
	cmd.Dir = mod
	// A cache that is a file, so that a golyze that wrongly builds another
	// fails there instead of starting the chain.
	cmd.Env = append(cmd.Environ(), "GOLYZE_CACHE="+write("not-a-directory", ""))
	out, err := cmd.CombinedOutput()
	if !strings.Contains(string(out), `unknown rule "local/r"`) {
		t.Errorf("want an unknown rule, got %v:\n%s", err, out)
	}
}
