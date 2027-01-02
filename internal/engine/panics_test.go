package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nishanths/exhaustive/passes/exhaustive"
	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/load"
)

func TestFoldFailures(t *testing.T) {
	a, helper := &analysis.Analyzer{Name: "a"}, &analysis.Analyzer{Name: "helper"}
	failed := func(a *analysis.Analyzer, pkg string, dependency bool, err error) error {
		path, _, _ := strings.Cut(pkg, " ")
		return &driver.AnalyzerError{Package: &load.Package{ID: pkg, PkgPath: path}, Dependency: dependency, Analyzer: a, Err: err}
	}
	panicked := func(a *analysis.Analyzer, pkg string, dependency bool) error {
		return failed(a, pkg, dependency, &driver.PanicError{Value: "no", Stack: "stack of " + pkg + "\n"})
	}
	other, no := errors.New("other"), errors.New("no")
	got := fmt.Sprintf("%q", foldFailures([]error{
		panicked(a, "p2", false), other, panicked(helper, "p1", false), panicked(a, "p1", false), panicked(a, "p3", false),
		panicked(a, "a", true), panicked(a, "p1 [p2.test]", true),
		failed(a, "p1", false, no), failed(a, "d2", true, no), failed(a, "p2", false, no), failed(a, "d1", true, no),
	}, nil, func(*driver.AnalyzerError) []*linters.Check { return nil }))
	want := fmt.Sprintf("%q", []error{
		errors.New("p1: a: panic: no\nit also panicked in 3 other packages\nstack of p1"), other, errors.New("p1: helper: panic: no\nstack of p1"),
		errors.New("p1: a: no"), errors.New("d1: a: no\nit also failed in 1 other package"), errors.New("p2: a: no"),
	})
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// A rule that fails on a dependency lacks facts for the packages that import it, so the
// run fails, also when a cache has all other packages.
func TestRuleFailsOnDependency(t *testing.T) {
	fails := func(path string, err error) func(*analysis.Pass) (any, error) {
		return func(pass *analysis.Pass) (any, error) {
			if pass.Pkg.Path() != path {
				return nil, nil
			}
			if err == nil {
				panic("no")
			}
			return nil, err
		}
	}
	nothing := func(*analysis.Pass) (any, error) { return nil, nil }
	facts, no := []analysis.Fact{new(codedFact)}, errors.New("no")
	leaves := func(pass *analysis.Pass) (any, error) {
		if pass.Pkg.Path() == "example.com/lib" {
			runtime.Goexit()
		}
		return nil, nil
	}
	helper := &analysis.Analyzer{Name: "helper", Doc: "helper", Run: fails("example.com/lib", nil)}
	useGoRules(t,
		&analysis.Analyzer{Name: "panics", Doc: "panics", FactTypes: facts, Run: fails("example.com/lib", nil)},
		&analysis.Analyzer{Name: "errs", Doc: "errs", FactTypes: facts, Run: fails("example.com/lib", no)},
		&analysis.Analyzer{Name: "std", Doc: "std", FactTypes: facts, Run: fails("unicode/utf8", no)},
		&analysis.Analyzer{Name: "needs", Doc: "needs", FactTypes: facts, Requires: []*analysis.Analyzer{helper}, Run: nothing},
		&analysis.Analyzer{Name: "leaves", Doc: "leaves", FactTypes: facts, Run: leaves},
		&analysis.Analyzer{Name: "needsleaves", Doc: "needsleaves", FactTypes: facts, Requires: []*analysis.Analyzer{{Name: "leaveshelper", Doc: "leaveshelper", Run: leaves}}, Run: nothing},
		&analysis.Analyzer{Name: "nofacts", Doc: "nofacts", Run: fails("example.com/lib", no)},
		&analysis.Analyzer{Name: "cgo", Doc: "cgo", FactTypes: facts, Run: fails("runtime/cgo", no)},
	)
	const off = "\nto run golyze without it, set %[1]s to off in .golyze.yaml"
	for _, tc := range []struct{ name, config, want string }{
		{"panic", "rules:\n  local/panics: error\n", "example.com/lib: local/panics: panic: no" + fmt.Sprintf(off, "local/panics") + "\ngoroutine "},
		{"error", "rules:\n  local/errs: error\n", "example.com/lib: local/errs: no" + fmt.Sprintf(off, "local/errs")},
		{"standard library", "rules:\n  local/std: error\n", "unicode/utf8: local/std: no" + fmt.Sprintf(off, "local/std")},
		{"Goexit", "rules:\n  local/leaves: error\n", "example.com/lib: local/leaves: it ended its goroutine instead of returning"},
		{"Goexit in what the rule requires", "rules:\n  local/needsleaves: error\n", "example.com/lib: leaveshelper: it ended its goroutine instead of returning"},
		{"what the rule requires", "rules:\n  local/needs: error\n", "example.com/lib: helper: panic: no" + fmt.Sprintf(off, "local/needs") + "\ngoroutine "},
		{"no facts", "rules:\n  local/nofacts: error\n", ""},
		{"off", "rules:\n  local/errs: off\n  local/nofacts: error\n", ""},
		{"off where the import is", "rules:\n  local/errs: error\n", ""},
		{"without cgo's types", "rules:\n  local/cgo: error\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := newNestedTree(t, map[string]string{
				"lib/go.mod": "module example.com/lib\n\ngo 1.27\n", "lib/lib.go": "package lib\n\nimport \"unicode/utf8\"\n\nvar Max = utf8.UTFMax\n",
				"m/go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
				"m/.golyze.yaml": tc.config,
				"m/a/a.go":       "package a\n\nimport \"example.com/lib\"\n\nvar Max = lib.Max\n",
				"m/b/b.go":       "package b\n",
			})
			if tc.name == "without cgo's types" {
				n.put(map[string]string{"m/b/b.go": "package b\n\nimport _ \"runtime/cgo\"\n"})
			}
			if tc.name == "off where the import is" {
				n.put(map[string]string{"m/a/.golyze.yaml": "rules:\n  local/errs: off\n"})
			}
			for _, run := range []string{"first", "same", "edited"} {
				if run == "edited" {
					n.put(map[string]string{"m/a/b.go": "package a\n"})
				}
				res, err := Run(Options{Dir: filepath.Join(n.dir, "m"), Patterns: []string{"./..."}, Configs: config.Nearest(Presets), CacheDir: n.cache})
				if err != nil {
					t.Fatal(err)
				}
				switch {
				case tc.want == "" && len(res.Errors) > 0:
					t.Errorf("%s run: %v", run, res.Errors)
				case tc.want != "" && (len(res.Errors) != 1 || !strings.HasPrefix(res.Errors[0].Error(), tc.want)):
					t.Errorf("%s run: got %q, want %q", run, res.Errors, tc.want)
				}
			}
		})
	}
}

// The functions in the variables of a dependency are not checked for a rule that takes its
// facts from declarations, and such a rule expects a type of all that it sees.
func TestRuleWithFactsOfDeclarationsOnDependency(t *testing.T) {
	useGoRules(t, exhaustive.Analyzer)
	n := newNestedTree(t, map[string]string{
		"lib/go.mod":     "module example.com/lib\n\ngo 1.27\n",
		"lib/lib.go":     "package lib\n\ntype T int\n\nconst (\n\tA T = iota\n\tB\n)\n\nvar Size, Sizes = func() int {\n\tconst n = 1\n\treturn n\n}, []func() int{func() int {\n\tconst n = 2\n\treturn n\n}}\n",
		"m/go.mod":       "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
		"m/.golyze.yaml": "rules:\n  local/exhaustive: error\n",
		"m/m.go":         "package m\n\nimport \"example.com/lib\"\n\nfunc F(t lib.T) {\n\tswitch t {\n\tcase lib.A:\n\t}\n}\n",
	})
	res, err := Run(Options{Dir: filepath.Join(n.dir, "m"), Patterns: []string{"./..."}, Configs: config.Nearest(Presets), CacheDir: n.cache})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) > 0 || len(res.Issues) != 1 || !strings.Contains(res.Issues[0].Text, "lib.B") {
		t.Errorf("got %v and the errors %v, want the missing lib.B", res.Issues, res.Errors)
	}
}

// The message of a rule that panics has its ID and what to do.
func TestPanickingRule(t *testing.T) {
	GoRules, IsWorker = []*analysis.Analyzer{{Name: "r", Doc: "r", Run: func(*analysis.Pass) (any, error) { panic("no") }}}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	n := newNestedTree(t, map[string]string{".golyze.yaml": "rules:\n  local/r: error\n", "m.go": "package m\n", "a/a.go": "package a\n"})
	res, err := Run(Options{Dir: n.dir, Patterns: []string{"./..."}, Configs: config.Nearest(Presets)})
	const want = "example.com/m: local/r: panic: no\nit also panicked in 1 other package\nto run golyze without it, set local/r to off in .golyze.yaml\ngoroutine "
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || !strings.HasPrefix(res.Errors[0].Error(), want) {
		t.Errorf("got %v", res.Errors)
	}
}

func TestConfigDirInOptions(t *testing.T) {
	var file string
	rule := &analysis.Analyzer{Name: "file", Doc: "says what the file has", Run: func(pass *analysis.Pass) (any, error) {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		pass.Reportf(pass.Files[0].Name.Pos(), "%s", strings.TrimSpace(string(b)))
		return nil, nil
	}}
	rule.Flags.StringVar(&file, "file", "", "a `file` to read")
	GoRules, IsWorker = []*analysis.Analyzer{rule}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	n := newNestedTree(t, map[string]string{
		"conf/base.yaml": "rules:\n  local/file: { level: error, options: { file: \"${configDir}/names.txt\" } }\n", "conf/names.txt": "found\n",
		".golyze.yaml": "extends: [./conf/base.yaml]\n",
		"m.go":         "package m\n", "a/a.go": "package a\n",
	})
	n.want("from the root", "m.go:1 local/file", "a/a.go:1 local/file")
	if got, _, err := n.run("a", "", "."); err != nil || len(got) != 1 {
		t.Errorf("from a directory below: %v, %v", got, err)
	}
	for _, o := range goRuleOptions(rule) {
		if o.Usage != "a `file` to read" {
			t.Errorf("the usage of %s is %q", o.Name, o.Usage)
		}
	}
}

func TestGoRuleHome(t *testing.T) {
	GoRuleCounts = []int{0, 2, 1}
	t.Cleanup(func() { GoRuleCounts = nil })
	for i, want := range []string{"b", "b", "c", "this golyze"} {
		if got := goRuleHome([]string{"a", "b", "c"}, i); got != want {
			t.Errorf("rule %d is from %s, want %s", i, got, want)
		}
	}
}

func TestGoFilesWithoutGoMod(t *testing.T) {
	// A [ in the path is not part of a pattern.
	n := newNestedTree(t, map[string]string{
		"we[i]rd/go.mod": "module example.com/w\n\ngo 1.27\n", "we[i]rd/.golyze.yaml": "rules:\n  local/r: error\n",
		"we[i]rd/m.go": "package m\n", "we[i]rd/.golyze/rules/rules.go": "package rules\n",
	})
	n.wantError("we[i]rd", "unknown rule \"local/r\": the Go files in "+filepath.Join(n.dir, "we[i]rd", ".golyze", "rules")+" are not used, since it has no go.mod")
}
