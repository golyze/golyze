package worker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/pathname"
)

// TestStatefulRule runs a rule that writes to a map in a package variable on many
// packages, as published analyzers do that only go vet has run: it starts a process
// for each package.
func TestStatefulRule(t *testing.T) {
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
	const packages = 60
	mod := t.TempDir()
	rules := filepath.Join(mod, ".golyze", "rules")
	files := map[string]string{
		"go.mod":               "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml":         "rules:\n  local/twice: error\n  local/plain: error\n",
		".golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n",
		".golyze/rules/go.sum": string(sum),
		".golyze/rules/rules.go": `package rules

import "golang.org/x/tools/go/analysis"

var Analyzers = []*analysis.Analyzer{
	{Name: "plain", Doc: "x", Run: func(*analysis.Pass) (any, error) { return nil, nil }},
	{Name: "twice", Doc: "x", Run: run},
}

var seen map[string]int

func run(pass *analysis.Pass) (any, error) {
	seen = map[string]int{}
	for range 200 {
		for _, name := range pass.Pkg.Scope().Names() {
			seen[name]++
		}
	}
	if len(seen) != 2 || seen["A"] != 200 {
		pass.Reportf(pass.Files[0].Name.Pos(), "saw %v", seen)
	}
	return nil, nil
}
`,
	}
	for i := range packages {
		files[fmt.Sprintf("p%d/p.go", i)] = fmt.Sprintf("package p%d\n\nvar A, B%d int\n", i, i)
	}
	for name, content := range files {
		path := filepath.Join(mod, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{rules}, SourceDir: src, BuildID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		cmd := exec.Command(bin, "run", "--no-cache", "-v")
		cmd.Dir = mod
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		var said []string
		for line := range strings.Lines(string(out)) {
			if _, why, ok := strings.Cut(line, "ms "); ok && strings.Contains(why, "one package at a time") {
				said = append(said, strings.TrimSpace(why))
			}
		}
		want := "local/twice runs on one package at a time: " + filepath.Join(pathname.Real(rules), "rules.go") + ":13: writes to the package variable seen, and in 1 more place"
		if len(said) != 1 || said[0] != want {
			t.Fatalf("said %q, want %q\n%s", said, want, out)
		}
	}
}
