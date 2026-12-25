package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/macabu/inamedparam"
	"github.com/nishanths/exhaustive/passes/exhaustive"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/nilness"
	"golang.org/x/tools/go/analysis/passes/unusedresult"

	"github.com/golyze/golyze/internal/config"
)

// TestGoRuleSharingAnAnalyzer adds published analyzers that built-in rules
// run as Go rules: each rule keeps its own level and options.
func TestGoRuleSharingAnAnalyzer(t *testing.T) {
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	GoRules, IsWorker = []*analysis.Analyzer{nilness.Analyzer, unusedresult.Analyzer, exhaustive.Analyzer, inamedparam.Analyzer}, true
	code := `package p

import (
	"fmt"
	"strings"
)

type Color int

const (
	Red Color = iota
	Green
)

type I interface{ M(int) }

func F(c Color, x *int) {
	if x == nil {
		_ = *x
	}
	switch c {
	case Red:
	default:
	}
	fmt.Sprintf("a")
	strings.ToUpper("a")
}
`
	const (
		nilLine, ifaceLine, switchLine, sprintfLine, upperLine = 19, 15, 21, 25, 26
	)
	at := func(file string, line int, rule, level string) string {
		return fmt.Sprintf("%s:%d %s %s", file, line, rule, level)
	}
	builtins := func(level string, lines ...int) (out []string) {
		rules := map[int]string{nilLine: "govet/nilness", ifaceLine: "inamedparam/unnamed-interface-param", switchLine: "exhaustive/non-exhaustive", sprintfLine: "govet/unusedresult", upperLine: "govet/unusedresult"}
		for _, l := range lines {
			out = append(out, at("p/p.go", l, rules[l], level))
		}
		return out
	}
	goRules := func(level string, lines ...int) (out []string) {
		rules := map[int]string{nilLine: "local/nilness", ifaceLine: "local/inamedparam", switchLine: "local/exhaustive", sprintfLine: "local/unusedresult", upperLine: "local/unusedresult"}
		for _, l := range lines {
			out = append(out, at("p/p.go", l, rules[l], level))
		}
		return out
	}
	const errorRules = "rules:\n  govet/nilness: error\n  govet/unusedresult: error\n  exhaustive/non-exhaustive: error\n  inamedparam/unnamed-interface-param: error\n"
	const builtinOptions = `rules:
  govet/unusedresult: {level: error, options: {funcs: strings.ToUpper}}
  exhaustive/non-exhaustive: {level: error, options: {default-signifies-exhaustive: true}}
  inamedparam/unnamed-interface-param: {level: error, options: {skip-single-param: true}}
`
	const goRuleOptionsOnly = `  local/unusedresult: {level: warning, options: {funcs: strings.ToUpper}}
  local/exhaustive: {level: warning, options: {d: true}}
  local/inamedparam: {level: warning, options: {skip-single-param: true}}
`
	cases := []struct {
		name, config string
		want         []string
	}{
		{
			name:   "Go rules at shadow",
			config: errorRules + "  local/nilness: shadow\n  local/unusedresult: shadow\n  local/exhaustive: shadow\n  local/inamedparam: shadow\n",
			want: slices.Concat(
				builtins("error", nilLine, ifaceLine, switchLine, sprintfLine),
				goRules("shadow", nilLine, ifaceLine, switchLine, sprintfLine)),
		},
		{
			name:   "options of the Go rules",
			config: errorRules + goRuleOptionsOnly,
			want: slices.Concat(
				builtins("error", nilLine, ifaceLine, switchLine, sprintfLine),
				goRules("warning", upperLine)),
		},
		{
			name:   "options of the built-in rules",
			config: builtinOptions + "  local/unusedresult: warning\n  local/exhaustive: warning\n  local/inamedparam: warning\n",
			want: slices.Concat(
				builtins("error", upperLine),
				goRules("warning", ifaceLine, switchLine, sprintfLine)),
		},
		{
			name: "options of a Go rule beside another govet rule with options",
			config: "rules:\n  govet/shadow: {level: error, options: {strict: true}}\n" +
				"  local/unusedresult: {level: error, options: {funcs: strings.ToUpper}}\n",
			want: goRules("error", upperLine),
		},
		{
			name: "options per file of a built-in rule",
			config: errorRules + "  local/unusedresult: {level: warning, options: {funcs: strings.ToUpper}}\n" +
				"overrides:\n  - files: [\"q/**\"]\n    rules:\n      govet/unusedresult: {level: error, options: {funcs: strings.ToUpper}}\n" +
				"      local/nilness: shadow\n",
			want: slices.Concat(
				builtins("error", nilLine, ifaceLine, switchLine, sprintfLine),
				goRules("warning", upperLine),
				[]string{
					at("q/q.go", nilLine, "govet/nilness", "error"), at("q/q.go", nilLine, "local/nilness", "shadow"),
					at("q/q.go", ifaceLine, "inamedparam/unnamed-interface-param", "error"),
					at("q/q.go", switchLine, "exhaustive/non-exhaustive", "error"),
					// Both report line 26 there, and the error is kept.
					at("q/q.go", upperLine, "govet/unusedresult", "error"),
				}),
		},
		// Last: the runs before must leave no option in a variable.
		{
			name:   "no options",
			config: errorRules,
			want:   builtins("error", nilLine, ifaceLine, switchLine, sprintfLine),
		},
	}
	cacheDir := t.TempDir()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": tc.config, "p/p.go": code}
			if tc.name == "options per file of a built-in rule" {
				files["q/q.go"] = code
			}
			writeTree(t, dir, files)
			cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(tc.want)
			// The second run takes the findings from the cache.
			for range 2 {
				res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, is := range res.Issues {
					rel, _ := filepath.Rel(dir, is.Pos.Filename)
					got = append(got, at(filepath.ToSlash(rel), is.Pos.Line, is.Rule, is.Level))
				}
				slices.Sort(got)
				if !slices.Equal(got, tc.want) {
					t.Errorf("findings:\n%q\nwant:\n%q", got, tc.want)
				}
			}
		})
	}
}

// TestGoRuleSharingAnAnalyzerInLaterWaves changes an API, so that the importer,
// whose entry was good so far, is computed in a second wave: the round of the
// Go rule in the first one must not leave its options behind.
func TestGoRuleSharingAnAnalyzerInLaterWaves(t *testing.T) {
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
	GoRules, IsWorker = []*analysis.Analyzer{unusedresult.Analyzer}, true
	const goRule = "  local/unusedresult: {level: warning, options: {funcs: strings.ToUpper}}\n"
	for name, rules := range map[string]string{
		"options of the Go rule":       "  govet/unusedresult: error\n" + goRule,
		"options of the built-in rule": "  govet/unusedresult: {level: error, options: {funcs: fmt.Sprintf}}\n" + goRule,
	} {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.27\n",
				"golyze.yaml": "rules:\n" + rules,
				"a/a.go":      "package a\n\nfunc A() {}\n",
				"b/b.go":      "package b\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n\n\t\"example.com/m/a\"\n)\n\nfunc B() {\n\ta.A()\n\tfmt.Sprintf(\"a\")\n\tstrings.ToUpper(\"a\")\n}\n",
			})
			want := []string{
				"b/b.go:12:2 govet/unusedresult unusedresult: result of fmt.Sprintf call not used",
				"b/b.go:13:2 local/unusedresult result of strings.ToUpper call not used",
			}
			if got, _ := lintTree(t, dir, cacheDir); !slices.Equal(got, want) {
				t.Errorf("findings: %q, want %q", got, want)
			}
			writeTree(t, dir, map[string]string{"a/a.go": "package a\n\nfunc A(...int) {}\n"})
			got, log := lintTree(t, dir, cacheDir)
			if !strings.Contains(log, "wave 2") {
				t.Fatalf("one wave only:\n%s", log)
			}
			if !slices.Equal(got, want) {
				t.Errorf("findings: %q, want %q", got, want)
			}
		})
	}
}
