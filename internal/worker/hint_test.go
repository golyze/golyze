package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestHint runs an analyzer that attaches hints with golyze's hint package
// in golyze, without and with a filled cache, and then as an ordinary
// analyzer: under analysistest and under singlechecker.
func TestHint(t *testing.T) {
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
	golyze, err := readMod(src)
	if err != nil {
		t.Fatal(err)
	}
	// The rule module is also built without golyze here, so it names all that
	// analysistest needs, in the versions the copied go.sum has.
	requires := "require github.com/golyze/golyze/hint v0.0.0\n"
	for _, r := range golyze.Require {
		if strings.HasPrefix(r.Mod.Path, "golang.org/x/") {
			requires += "require " + r.Mod.Path + " " + r.Mod.Version + "\n"
		}
	}
	const token = "package token\n\nimport \"time\"\n\nfunc now() time.Time { return time.Now() }\n"
	write("go.mod", "module example.com/m\n\ngo 1.27\n")
	write("golyze.yaml", "rules:\n  local/clock: error\n")
	write("token/token.go", token)
	write(".golyze/rules/go.mod", "module example.com/m/rules\n\ngo 1.27\n\n"+requires+"\nreplace github.com/golyze/golyze/hint => "+filepath.Join(src, "hint")+"\n")
	write(".golyze/rules/go.sum", string(sum))
	write(".golyze/rules/rules.go", `package rules

import (
	"go/ast"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"

	"github.com/golyze/golyze/hint"
)

var Analyzers = []*analysis.Analyzer{Clock}

var Clock = &analysis.Analyzer{Name: "clock", Doc: "use Clock instead of time.Now", Run: func(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if fn := typeutil.StaticCallee(pass.TypesInfo, call); fn != nil && fn.FullName() == "time.Now" {
				pass.Report(hint.Attach(analysis.Diagnostic{
					Pos:     call.Pos(),
					Message: "do not call time.Now",
				}, "use clock.Now so tests can control time"))
			}
			return true
		})
	}
	return nil, nil
}}
`)
	write(".golyze/rules/rules_test.go", `package rules

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestClock(t *testing.T) { analysistest.Run(t, analysistest.TestData(), Clock, "token") }
`)
	write(".golyze/rules/testdata/src/token/token.go", strings.Replace(token, " }\n", " } // want `^do not call time.Now$`\n", 1))
	write(".golyze/rules/cmd/clock/main.go", `package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"example.com/m/rules"
)

func main() { singlechecker.Main(rules.Clock) }
`)
	rules := filepath.Join(mod, ".golyze", "rules")
	bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{rules}, SourceDir: src, BuildID: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if held := InfoOf(bin).Held; len(held) > 0 {
		t.Errorf("the hint package costs the rule its cutoffs: %q", held)
	}
	cache := t.TempDir()
	run := func(dir, name string, args ...string) (stdout, stderr string) {
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "GOLYZE_CACHE="+cache)
		var out, errs strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errs
		_ = cmd.Run() // fails when there are findings; the output is compared
		return out.String(), errs.String()
	}
	formats := []struct{ name, want string }{
		{"text", "token/token.go:5:31: do not call time.Now (local/clock)\n\thint: use clock.Now so tests can control time\n"},
		{"agent", "token/token.go:5:31: local/clock: do not call time.Now (hint: use clock.Now so tests can control time)\n"},
		{"json", `"Text":"do not call time.Now","Hint":"use clock.Now so tests can control time"`},
	}
	for _, state := range []string{"empty", "filled"} {
		for _, f := range formats {
			if state == "empty" {
				cache = t.TempDir()
			}
			got, log := run(mod, bin, "run", "-v", "-format", f.name)
			if !strings.Contains(got, f.want) {
				t.Errorf("%s with the cache %s:\n%s\nwant\n%s\n%s", f.name, state, got, f.want, log)
			}
			if computed := strings.Contains(log, "(1 linted"); computed != (state == "empty") {
				t.Errorf("%s with the cache %s: computed the package: %v\n%s", f.name, state, computed, log)
			}
		}
	}
	if out, errs := run(rules, "go", "test", "."); !strings.HasPrefix(out, "ok ") {
		t.Errorf("analysistest:\n%s%s", out, errs)
	}
	checker := filepath.Join(t.TempDir(), "clock")
	if out, errs := run(rules, "go", "build", "-o", checker, "./cmd/clock"); out+errs != "" {
		t.Fatalf("building the singlechecker command:\n%s%s", out, errs)
	}
	if _, got := run(mod, checker, "./token"); !strings.HasSuffix(got, "token.go:5:31: do not call time.Now\n") || strings.Count(got, "\n") != 1 {
		t.Errorf("singlechecker printed:\n%s", got)
	}
}
