package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestCutoffsWithGoRules edits a dependency's API and go.mod under a rule
// that looks at calls only, and under one that also lists what an import
// declares. The first keeps the importer's entry; the second must see the
// new name in the importer.
func TestCutoffsWithGoRules(t *testing.T) {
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
	const (
		calls = `for _, f := range pass.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					pass.Reportf(c.Pos(), "call of %s", pass.TypesInfo.TypeOf(c.Fun))
				}
				return true
			})
		}`
		names = `for _, p := range pass.Pkg.Imports() {
			pass.Reportf(pass.Files[0].Name.Pos(), "%s declares %v", p.Name(), p.Scope().Names())
		}
		_ = ast.Inspect`
	)
	computed := regexp.MustCompile(`computed (\d+) packages`)
	// computes is how many packages an edit of the API, and one of go.mod,
	// computes out of the two.
	for _, tc := range []struct {
		name, body string
		held       bool
		computes   [2]int
	}{{"calls", calls, false, [2]int{1, 0}}, {"names", names, true, [2]int{2, 2}}} {
		t.Run(tc.name, func(t *testing.T) {
			mod, cache := t.TempDir(), t.TempDir()
			rules := filepath.Join(mod, ".golyze", "rules")
			write := func(path, content string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			goMod := "module example.com/m\n\ngo 1.27\n"
			write(filepath.Join(mod, "go.mod"), goMod)
			write(filepath.Join(mod, "golyze.yaml"), "rules:\n  local/r: error\n")
			d := filepath.Join(mod, "d", "d.go")
			write(d, "package d\n\nfunc New() int { return 1 }\n")
			write(filepath.Join(mod, "p", "p.go"), "package p\n\nimport \"example.com/m/d\"\n\nvar V = d.New()\n")
			write(filepath.Join(rules, "go.mod"), "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n")
			write(filepath.Join(rules, "go.sum"), string(sum))
			write(filepath.Join(rules, "rules.go"), "package rules\n\nimport (\n\t\"go/ast\"\n\n\t\"golang.org/x/tools/go/analysis\"\n)\n\nvar Analyzers = []*analysis.Analyzer{{Name: \"r\", Doc: \"r\", Run: func(pass *analysis.Pass) (any, error) {\n"+tc.body+"\n\treturn nil, nil\n}}}\n")
			bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{rules}, SourceDir: src, BuildID: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if held := Scanned(bin); len(held) > 0 != tc.held {
				t.Errorf("reasons %q, want some: %v", held, tc.held)
			}
			run := func(args ...string) (issues, log string) {
				t.Helper()
				cmd := exec.Command(bin, append([]string{"run", "-format", "text"}, args...)...)
				cmd.Dir = mod
				cmd.Env = append(os.Environ(), "GOLYZE_CACHE="+cache)
				var out, errs strings.Builder
				cmd.Stdout, cmd.Stderr = &out, &errs
				_ = cmd.Run() // exits with 1 when it reports issues
				if cmd.ProcessState.ExitCode() > 1 {
					t.Fatalf("exit code %d\n%s", cmd.ProcessState.ExitCode(), errs.String())
				}
				return out.String(), errs.String()
			}
			run()
			for i, edit := range []struct{ what, path, content string }{
				{"API", d, "package d\n\nfunc New() int { return 1 }\n\nfunc Added() {}\n"},
				{"go.mod", filepath.Join(mod, "go.mod"), goMod + "\n// edited\n"},
			} {
				write(edit.path, edit.content)
				got, log := run("-v")
				if want, _ := run("-no-cache"); got != want {
					t.Errorf("after the %s edit:\n%s\nwithout the cache:\n%s", edit.what, got, want)
				}
				n := 0
				for _, m := range computed.FindAllStringSubmatch(log, -1) {
					k, _ := strconv.Atoi(m[1])
					n += k
				}
				if n != tc.computes[i] {
					t.Errorf("the %s edit computed %d packages, want %d\n%s", edit.what, n, tc.computes[i], log)
				}
			}
		})
	}
}
