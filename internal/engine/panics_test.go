package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/driver"
)

func TestFoldPanics(t *testing.T) {
	a, helper := &analysis.Analyzer{Name: "a"}, &analysis.Analyzer{Name: "helper"}
	panicked := func(a *analysis.Analyzer, pkg string) error {
		return &driver.PanicError{Package: pkg, Analyzer: a, Value: "no", Stack: "stack of " + pkg + "\n"}
	}
	other := errors.New("other")
	got := fmt.Sprintf("%q", foldPanics([]error{panicked(a, "p2"), other, panicked(helper, "p1"), panicked(a, "p1"), panicked(a, "p3")}, nil))
	want := fmt.Sprintf("%q", []error{
		errors.New("p1: a: panic: no\nit also panicked in 2 other packages\nstack of p1"), other, errors.New("p1: helper: panic: no\nstack of p1"),
	})
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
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
