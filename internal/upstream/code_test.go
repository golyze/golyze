package upstream

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/linters"
)

func TestLinterModules(t *testing.T) {
	const registry = `package linters

type Linter struct{ Name string }

func register(*Linter) {}

func check(any) {}
`
	files := map[string]string{
		"go.mod": `module example.com/golyze

go 1.27

require (
	example.com/alpha v1.0.0
	example.com/beta v1.0.0
	example.com/frame v1.0.0
)

replace (
	example.com/alpha => ./alpha
	example.com/beta => ./internal/third_party/beta
	example.com/frame => ./frame
)
`,
		"alpha/go.mod":                       "module example.com/alpha\n",
		"alpha/alpha.go":                     "package alpha\n\nvar Analyzer int\n",
		"frame/go.mod":                       "module example.com/frame\n",
		"frame/frame.go":                     "package frame\n\nvar Pass int\n",
		"internal/third_party/beta/go.mod":   "module example.com/beta\n",
		"internal/third_party/beta/beta.go":  "package beta\n\nvar Analyzer int\n",
		"internal/third_party/parts/part.go": "package parts\n\nimport \"example.com/frame\"\n\nvar Analyzer = frame.Pass\n",
		"internal/helper/helper.go":          "package helper\n\nimport \"example.com/frame\"\n\nfunc Help() int { return frame.Pass }\n",
		"internal/linters/registry.go":       registry,
		"internal/linters/linters.go": `package linters

import (
	"example.com/alpha"
	"example.com/beta"
	"example.com/golyze/internal/helper"
	"example.com/golyze/internal/third_party/parts"
)

func init() {
	register(alphaLinter())
	register(betaLinter())
	register(partsLinter())
	register(&Linter{Name: "none"})
}

var settings = alpha.Analyzer

func alphaLinter() *Linter {
	check(settings)
	return &Linter{Name: "alpha"}
}

func betaLinter() *Linter {
	l := &Linter{Name: "be" + "ta"}
	check(beta.Analyzer + helper.Help())
	return l
}

func partsLinter() *Linter {
	check(parts.Analyzer)
	return &Linter{Name: "parts"}
}
`,
	}
	copies := map[string]Copy{"parts": {Module: Module{Module: "example.com/origin"}}}
	repo := t.TempDir()
	writeFiles(t, repo, files)
	got, all, err := linterModules(repo, "example.com/golyze/internal/linters", copies)
	if err != nil {
		t.Fatal(err)
	}
	wantModules := map[string][]string{
		"alpha": {"example.com/alpha"},
		"beta":  {"example.com/beta", "example.com/frame"},
		"parts": {"example.com/frame", "example.com/origin"},
		"none":  nil,
	}
	if !reflect.DeepEqual(got, wantModules) {
		t.Errorf("the linters use %q, want %q", got, wantModules)
	}
	if want := []string{"example.com/alpha", "example.com/beta", "example.com/frame", "example.com/origin"}; !slices.Equal(all, want) {
		t.Errorf("the package uses %q, want %q", all, want)
	}

	writeFiles(t, repo, map[string]string{"internal/linters/loop.go": `package linters

func init() {
	for _, name := range []string{"x", "y"} {
		register(&Linter{Name: name})
	}
}
`})
	_, _, err = linterModules(repo, "example.com/golyze/internal/linters", copies)
	if err == nil || !strings.Contains(err.Error(), "loop.go:5:3: cannot tell the name of the linter") {
		t.Errorf("a linter without a constant name gives the error %v", err)
	}
}

func TestAnalyzers(t *testing.T) {
	analyzer := func(set ...string) *analysis.Analyzer {
		a := &analysis.Analyzer{}
		for _, name := range []string{"kept", "one", "both"} {
			a.Flags.Bool(name, false, "")
		}
		for _, name := range set {
			if err := a.Flags.Set(name, "true"); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}
	_, all, changed := analyzers(&linters.Linter{Checks: []*linters.Check{
		{Analyzer: &analysis.Analyzer{Requires: []*analysis.Analyzer{analyzer("both", "one")}}},
		{Analyzer: analyzer("both")},
	}})
	if want := []string{"both", "kept", "one"}; !slices.Equal(all, want) {
		t.Errorf("the flags are %q, want %q", all, want)
	}
	if want := []string{"both"}; !slices.Equal(changed, want) {
		t.Errorf("the changed flags are %q, want %q", changed, want)
	}
}

func TestUnreadable(t *testing.T) {
	t.Setenv("GOPROXY", "off")
	if _, err := Fetch(Module{"example.com/missing", "v1.0.0"}); err == nil || !strings.Contains(err.Error(), "downloading example.com/missing v1.0.0") {
		t.Errorf("a module that cannot be read gives the error %v", err)
	}
	repo := t.TempDir()
	writeFiles(t, repo, map[string]string{LintersFile: "linters:\n  alpha:\n    module: [x]\n", OptionsFile: "", CopiesFile: ""})
	if _, err := Load(repo); err == nil || !strings.Contains(err.Error(), "field module not found") {
		t.Errorf("a misspelled field gives the error %v", err)
	}
	if r, err := LoadEarlier(repo); err != nil || len(r.Linters) != 1 {
		t.Errorf("a field that is gone since: %v, %v", r, err)
	}
}
