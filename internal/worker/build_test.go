package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestBuildForAnotherSystem builds the rules in a run that is about another
// system, and changes a module they take from a directory: the binary must
// run here, and be built again. The second build has a build tag. The rules are
// behind a symbolic link, from which the path of that module does not lead to it.
func TestBuildForAnotherSystem(t *testing.T) {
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
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(mod, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	write("golyze.yaml", "rules:\n  local/r: error\n")
	write("main.go", "package main\n\nfunc main() {}\n")
	write("tools/lib/go.mod", "module example.com/lib\n\ngo 1.27\n")
	write("tools/lib/lib.go", "package lib\n\nconst Text = \"first text\"\n")
	write("tools/rules/go.mod", "module example.com/m/rules\n\ngo 1.27\n\nrequire (\n\texample.com/lib v0.0.0\n\tgolang.org/x/tools v0.54.0\n)\n\nreplace example.com/lib => ../lib\n")
	write("tools/rules/go.sum", string(sum))
	write("tools/rules/rules.go", `package rules

import (
	"golang.org/x/tools/go/analysis"

	"example.com/lib"
)

var Analyzers = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(pass *analysis.Pass) (any, error) {
	pass.Reportf(pass.Files[0].Name.Pos(), "%s", lib.Text)
	return nil, nil
}}}
`)
	if err := os.Mkdir(filepath.Join(mod, ".golyze"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../tools/rules", filepath.Join(mod, ".golyze", "rules")); err != nil {
		t.Skip(err)
	}
	goos := "linux"
	if runtime.GOOS == goos {
		goos = "darwin"
	}
	o := Options{CacheDir: t.TempDir(), RuleDirs: []string{filepath.Join(mod, ".golyze", "rules")}, SourceDir: src, BuildID: "test", Env: append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")}
	for i, want := range []string{"first text", "second text"} {
		if i > 0 {
			o.Tags = []string{"golyze_honor_foreign"}
		}
		write("tools/lib/lib.go", "package lib\n\nconst Text = \""+want+"\"\n")
		bin, err := Build(o)
		if err != nil {
			t.Fatal(err)
		}
		if held := InfoOf(bin).Held; len(held) > 0 {
			t.Errorf("the scan failed: %q", held)
		}
		cmd := exec.Command(bin, "run", "-format", "text", "-no-cache")
		cmd.Dir = mod
		out, err := cmd.CombinedOutput()
		if !strings.Contains(string(out), want+" (local/r)") {
			t.Errorf("want %q, got %v:\n%s", want, err, out)
		}
		// With its tags, the build does what the golyze that asked for it does.
		write("main.go", "package main //nolint\n\nfunc main() {}\n")
		cmd = exec.Command(bin, "run", "-format", "text", "-no-cache")
		cmd.Dir = mod
		if out, err := cmd.CombinedOutput(); strings.Contains(string(out), want) == (i > 0) {
			t.Errorf("tags %q: %v:\n%s", o.Tags, err, out)
		}
		write("main.go", "package main\n\nfunc main() {}\n")
		// Only the built golyze knows which module a Go rule comes from.
		cmd = exec.Command(bin, "config", "show", "main.go")
		cmd.Dir = mod
		out, err = cmd.CombinedOutput()
		if !strings.Contains(string(out), "defined in .golyze/rules\n") {
			t.Errorf("config show: %v:\n%s", err, out)
		}
	}
}
