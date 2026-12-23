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
		names = `var reach func(p *types.Package)
		reach = func(p *types.Package) {
			for _, d := range p.Imports() {
				text += d.Name() + " " + strings.Join(d.Scope().Names(), " ") + "; "
				reach(d)
			}
		}
		text = ""
		reach(pass.Pkg)
		pass.Reportf(pass.Files[0].Name.Pos(), "reaches %s", text)
		_ = ast.Inspect`
	)
	computed := regexp.MustCompile(`computed (\d+) packages`)
	// computes is how many packages of the four each edit computes.
	for _, tc := range []struct {
		name, body string
		held       bool
		computes   []int
	}{{"calls", calls, false, []int{1, 0, 1, 1, 2}}, {"names", names, true, []int{2, 4, 2, 3, 2}}} {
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
			write(d, "package d\n\nimport \"example.com/m/e\"\n\nfunc New(on bool) int { return e.V }\n")
			write(filepath.Join(mod, "p", "p.go"), "package p\n\nimport \"example.com/m/d\"\n\nvar V = d.New(true)\n")
			e := filepath.Join(mod, "e", "e.go")
			write(e, "package e\n\nconst V = 1\n")
			write(filepath.Join(mod, "f", "f.go"), "package f\n\nconst F = 1\n")
			write(filepath.Join(rules, "go.mod"), "module example.com/m/rules\n\ngo 1.27\n\nrequire golang.org/x/tools v0.54.0\n")
			write(filepath.Join(rules, "go.sum"), string(sum))
			write(filepath.Join(rules, "rules.go"), "package rules\n\nimport (\n\t\"go/ast\"\n\t\"go/types\"\n\t\"strings\"\n\n\t\"golang.org/x/tools/go/analysis\"\n)\n\nvar _ types.Type\nvar _ = strings.Join\n\nvar Analyzers = []*analysis.Analyzer{{Name: \"r\", Doc: \"r\", Run: func(pass *analysis.Pass) (any, error) {\nvar text string\n_ = text\n"+tc.body+"\n\treturn nil, nil\n}}}\n")
			bin, err := Build(Options{CacheDir: t.TempDir(), RuleDirs: []string{rules}, SourceDir: src, BuildID: "test"})
			if err != nil {
				t.Fatal(err)
			}
			if held := InfoOf(bin).Held; len(held) > 0 != tc.held {
				t.Errorf("reasons %q, want some: %v", held, tc.held)
			}
			run := func(args ...string) (issues, log string) {
				t.Helper()
				cmd := exec.Command(bin, append([]string{"run", "-format", "text"}, args...)...)
				cmd.Dir = mod
				cmd.Env = append(cmd.Environ(), "GOLYZE_CACHE="+cache)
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
				{"API", d, "package d\n\nimport \"example.com/m/e\"\n\nfunc New(on bool) int { return e.V }\n\nfunc Added() {}\n"},
				{"go.mod", filepath.Join(mod, "go.mod"), goMod + "\n// edited\n"},
				{"unexported name", d, "package d\n\nimport \"example.com/m/e\"\n\nfunc New(on bool) int { return e.V }\n\nfunc added() {}\n"},
				{"import of an import", e, "package e\n\nimport _ \"example.com/m/f\"\n\nconst V = 1\n"},
				{"parameter name", d, "package d\n\nimport \"example.com/m/e\"\n\nfunc New(enabled bool) int { return e.V }\n\nfunc added() {}\n"},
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
