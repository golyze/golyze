package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"
)

// TestBuild builds golyze with a Go rule module and runs it on a module that
// breaks the rule. It needs the Go toolchain and the modules golyze requires
// in the module cache.
func TestBuild(t *testing.T) {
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
	rules := filepath.Join(mod, ".golyze", "rules")
	// `go mod init` writes the toolchain's full version, patch included.
	goLine := strings.TrimPrefix(runtime.Version(), "go")
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(mod, "go.mod"), "module example.com/m\n\ngo 1.27\n")
	write(filepath.Join(mod, ".golyze.yaml"), "rules:\n  local/noprint: error\n")
	write(filepath.Join(mod, "main.go"), "package main\n\nfunc main() { println(1) }\n")
	write(filepath.Join(rules, "go.mod"), "module example.com/m/rules\n\ngo "+goLine+"\n\nrequire golang.org/x/tools v0.54.0\n")
	var lines []string
	for l := range strings.SplitSeq(string(sum), "\n") {
		if strings.HasPrefix(l, "golang.org/x/") {
			lines = append(lines, l)
		}
	}
	write(filepath.Join(rules, "go.sum"), strings.Join(lines, "\n")+"\n")
	write(filepath.Join(rules, "rules.go"), `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
)

var Analyzers = []*analysis.Analyzer{{
	Name: "noprint",
	Doc:  "no println",
	Run: func(pass *analysis.Pass) (any, error) {
		for _, f := range pass.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "println" {
						pass.Reportf(c.Pos(), "do not use println")
					}
				}
				return true
			})
		}
		return nil, nil
	},
}}
`)
	bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{rules}, SourceDir: src, BuildID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", "--format", "text", "--no-cache")
	cmd.Dir = mod
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "do not use println (local/noprint)") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestGoVersion(t *testing.T) {
	for _, tt := range []struct {
		lines []string // go lines; "" is a module without one
		want  string
	}{
		{[]string{"1.27", "1.27.4"}, "1.27.4"},
		{[]string{"1.27.4", "1.27"}, "1.27.4"},
		{[]string{"1.27.4", "1.27.10"}, "1.27.10"},
		{[]string{"1.27", "1.21", ""}, "1.27"},
		{[]string{"1.27", "1.28rc1"}, "1.28rc1"},
	} {
		var mods []*modfile.File
		for _, l := range tt.lines {
			f := &modfile.File{}
			if l != "" {
				f.Go = &modfile.Go{Version: l}
			}
			mods = append(mods, f)
		}
		if got := goVersion(mods); got != tt.want {
			t.Errorf("goVersion(%q) = %s, want %s", tt.lines, got, tt.want)
		}
	}
}
