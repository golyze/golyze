package engine

import (
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
)

// useFixRules sets Go rules that report an identifier by its prefix and offer
// fixes for it: local/old one that renames it to new, local/far one that also
// edits the package's identifier named target, local/abroad one that edits an
// imported package, local/hinted only a hint, and
// local/broken one whose edits overlap.
func useFixRules(t *testing.T) {
	fix := func(edits ...analysis.TextEdit) []analysis.SuggestedFix {
		return []analysis.SuggestedFix{
			{Message: "hint: use another name"}, {Message: "advice"},
			{Message: "first", TextEdits: edits},
			{Message: "second", TextEdits: []analysis.TextEdit{{Pos: edits[0].Pos, NewText: []byte("never")}}},
		}
	}
	rename := func(id *ast.Ident) analysis.TextEdit {
		return analysis.TextEdit{Pos: id.Pos(), End: id.End(), NewText: []byte("new" + id.Name)}
	}
	rule := func(name string, fixes func(pass *analysis.Pass, id *ast.Ident) []analysis.SuggestedFix) *analysis.Analyzer {
		return &analysis.Analyzer{Name: name, Doc: name, Run: func(pass *analysis.Pass) (any, error) {
			for id := range identifiers(pass, name) {
				pass.Report(analysis.Diagnostic{Pos: id.Pos(), Message: id.Name, SuggestedFixes: fixes(pass, id)})
			}
			return nil, nil
		}}
	}
	GoRules, IsWorker = []*analysis.Analyzer{
		rule("old", func(_ *analysis.Pass, id *ast.Ident) []analysis.SuggestedFix { return fix(rename(id)) }),
		rule("far", func(pass *analysis.Pass, id *ast.Ident) []analysis.SuggestedFix {
			edits := []analysis.TextEdit{rename(id)}
			for target := range identifiers(pass, "target") {
				edits = append(edits, analysis.TextEdit{Pos: target.Pos(), NewText: []byte("a"), End: token.NoPos})
			}
			return fix(edits...)
		}),
		rule("abroad", func(pass *analysis.Pass, _ *ast.Ident) []analysis.SuggestedFix {
			return fix(analysis.TextEdit{Pos: pass.Pkg.Imports()[0].Scope().Lookup("Target").Pos(), NewText: []byte("x")})
		}),
		rule("hinted", func(*analysis.Pass, *ast.Ident) []analysis.SuggestedFix {
			return []analysis.SuggestedFix{{Message: "hint: use another name"}}
		}),
		rule("broken", func(_ *analysis.Pass, id *ast.Ident) []analysis.SuggestedFix { return fix(rename(id), rename(id)) }),
	}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
}

func identifiers(pass *analysis.Pass, prefix string) map[*ast.Ident]bool {
	out := map[*ast.Ident]bool{}
	for _, f := range pass.Files {
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && strings.HasPrefix(id.Name, prefix) {
				out[id] = true
			}
			return true
		})
	}
	return out
}

// fixTree lints dir and returns "file:line rule" per issue, with its fix as
// "safe" or "suggestion" and "file:start-end text" per edit, and the log.
func fixTree(t *testing.T, dir, cacheDir string, o Options) ([]string, string) {
	t.Helper()
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	o.Dir, o.Config, o.CacheDir, o.Log = dir, cfg, cacheDir, &log
	res, err := Run(o)
	if err != nil {
		t.Fatal(err)
	}
	rel := func(name string) string {
		r, _ := filepath.Rel(dir, name)
		return filepath.ToSlash(r)
	}
	var out []string
	for _, is := range res.Issues {
		line := fmt.Sprintf("%s:%d %s", rel(is.Pos.Filename), is.Pos.Line, is.Rule)
		if f := is.Fix(); f != nil {
			line += map[bool]string{true: " safe", false: " suggestion"}[f.Safe]
			for _, e := range f.Edits {
				line += fmt.Sprintf(" %s:%d-%d %q", rel(e.File), e.Start, e.End, e.Text)
			}
		}
		if f := is.OfferedFix(); f != nil && f.LeftOut != "" {
			line += " left out: " + f.LeftOut
		}
		out = append(out, line)
	}
	return out, log.String()
}

const fixGoMod = "module example.com/m\n\ngo 1.27\n"

func TestFixes(t *testing.T) {
	useFixRules(t)
	for name, tc := range map[string]struct {
		yaml  string
		files map[string]string
		want  []string
	}{
		"a Go rule is a suggestion, and the first fix with edits counts": {
			yaml:  "rules:\n  local/old: error\n",
			files: map[string]string{"a.go": "package m\n\nvar old1 int\n"},
			want:  []string{`a.go:3 local/old suggestion a.go:15-19 "newold1"`},
		},
		"golyze.yaml decides, and an override without the key goes back to the default": {
			yaml: "rules:\n  local/old: { level: error, fix: safe }\n  modernize/any: { level: error, fix: suggestion }\n" +
				"overrides:\n  - files: [b.go]\n    rules:\n      local/old: warning\n      modernize/any: warning\n",
			files: map[string]string{
				"a.go": "package m\n\nvar old1 int\n\nvar x interface{}\n",
				"b.go": "package m\n\nvar old2 int\n\nvar y interface{}\n",
			},
			want: []string{
				`a.go:3 local/old safe a.go:15-19 "newold1"`, `a.go:5 modernize/any suggestion a.go:31-42 "any"`,
				`b.go:3 local/old suggestion b.go:15-19 "newold2"`, `b.go:5 modernize/any safe b.go:31-42 "any"`,
			},
		},
		"a hint is no fix, and neither are edits that overlap": {
			yaml:  "rules:\n  local/hinted: error\n  local/broken: error\n",
			files: map[string]string{"a.go": "package m\n\nvar hinted1 int\n\nvar broken1 int\n"},
			want:  []string{"a.go:3 local/hinted", "a.go:5 local/broken left out: its edits overlap"},
		},
		"in another file": {
			yaml:  "rules:\n  local/far: error\n",
			files: map[string]string{"b.go": "package m\n\nvar far1 int\n", "a.go": "package m\n\nvar target int\n"},
			want:  []string{`b.go:3 local/far suggestion a.go:15-15 "a" b.go:15-19 "newfar1"`},
		},
		"not in a generated file": {
			yaml:  "rules:\n  local/far: error\n",
			files: map[string]string{"b.go": "package m\n\nvar far1 int\n", "a.go": "// Code generated by x. DO NOT EDIT.\n\npackage m\n\nvar target int\n"},
			want:  []string{"b.go:3 local/far left out: it edits a generated file"},
		},
		"not in an ignored file": {
			yaml:  "rules:\n  local/far: error\nignores: [a.go]\n",
			files: map[string]string{"b.go": "package m\n\nvar far1 int\n", "a.go": "package m\n\nvar target int\n"},
			want:  []string{"b.go:3 local/far left out: it edits a file that `ignores` matches"},
		},
		"not in another package": {
			yaml:  "rules:\n  local/abroad: error\n",
			files: map[string]string{"a.go": "package m\n\nimport \"example.com/m/b\"\n\nvar abroad1 = b.Target\n", "b/b.go": "package b\n\nvar Target int\n"},
			want:  []string{"a.go:5 local/abroad left out: it edits a file of another package"},
		},
		"the package with its tests, once": {
			yaml: "rules:\n  local/old: error\n",
			files: map[string]string{
				"a.go": "package m\n\nvar old1 int\n", "a_test.go": "package m\n\nvar old2 int\n", "x_test.go": "package m_test\n\nvar old3 int\n",
			},
			want: []string{
				`a.go:3 local/old suggestion a.go:15-19 "newold1"`, `a_test.go:3 local/old suggestion a_test.go:15-19 "newold2"`,
				`x_test.go:3 local/old suggestion x_test.go:20-24 "newold3"`,
			},
		},
		"moved by a line directive": {
			yaml:  "rules:\n  local/old: error\n",
			files: map[string]string{"a.go": "package m\n\n//line other.go:10\nvar old1 int\n"},
			want:  []string{`other.go:10 local/old suggestion a.go:34-38 "newold1"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tc.files["go.mod"], tc.files["golyze.yaml"] = fixGoMod, tc.yaml
			writeTree(t, dir, tc.files)
			for _, compare := range []bool{false, true} {
				if got, _ := fixTree(t, dir, "", Options{Compare: compare}); !slices.Equal(got, tc.want) {
					t.Errorf("compare %v: got\n%s\nwant\n%s", compare, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
				}
			}
		})
	}
}

// Fixes come from every form of the cache as from a run without it, also when
// no run before asked for them.
func TestFixesCached(t *testing.T) {
	useFixRules(t)
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      fixGoMod,
		"golyze.yaml": "rules:\n  local/old: error\n  local/hinted: error\n",
		"a/a.go":      "package a\n\nvar hinted1 int\n\nvar old1 int\n",
		"a/a_test.go": "package a\n\nvar old2 int\n",
		"b/b.go":      "package b\n\nvar old3 int\n",
	})
	check := func(when, logged string) {
		t.Helper()
		got, log := fixTree(t, dir, cacheDir, Options{Fixes: true})
		want, _ := fixTree(t, dir, "", Options{})
		if !slices.Equal(got, want) || !strings.Contains(strings.Join(want, "\n"), `suggestion b/b.go:15-19 "newold3"`) {
			t.Errorf("%s: got\n%s\nwant\n%s", when, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if !strings.Contains(log, logged) {
			t.Errorf("%s: no %q in the log:\n%s", when, logged, log)
		}
	}
	const unchanged = "no change since the last run"
	fixTree(t, dir, cacheDir, Options{})
	if got, log := fixTree(t, dir, cacheDir, Options{}); !strings.Contains(log, unchanged) || strings.Contains(strings.Join(got, ""), "suggestion") {
		t.Errorf("a run that did not ask: %q\n%s", got, log)
	}
	check("after a run that did not ask", unchanged)
	writeTree(t, dir, map[string]string{"a/a.go": "package a\n\nvar hinted1 int\n\n// Moved.\nvar old1 int\n"})
	check("after an edit of another package", "reported 4 issues after 1 waves")
	check("without a change", unchanged)
	// As if something had cleaned the cache.
	if err := os.RemoveAll(filepath.Join(cacheDir, "fixes")); err != nil {
		t.Fatal(err)
	}
	check("without the stored fixes", "reported 4 issues after 0 waves")
	check("after they were stored again", unchanged)
}

func TestFixKeyErrors(t *testing.T) {
	useFixRules(t)
	const none = " offers no fixes, so it cannot have the key `fix`"
	for yaml, want := range map[string]string{
		"rules:\n  local/old: { level: error, fix: suggestion }\n":                                              "",
		"rules:\n  modernize/any: { level: error, fix: safe }\n":                                                "",
		"rules:\n  staticcheck/SA4000: { level: error, fix: safe }\n":                                           "golyze.yaml:2: staticcheck/SA4000" + none,
		"rules:\n  govet/nilness: { level: off, fix: safe }\n":                                                  "golyze.yaml:2: govet/nilness" + none,
		"rules:\n  local/pat: { level: error, fix: suggestion }\n":                                              "golyze.yaml:2: local/pat" + none,
		"overrides:\n  - files: [\"**\"]\n    rules:\n      local/pat: { level: error, fix: safe }\n":           "golyze.yaml:4: local/pat" + none,
		"rules:\n  golyze/unused-suppression: { level: warning, fix: suggestion }\n":                            "",
		"rules:\n  golyze/suppression-reason: { level: warning, fix: safe }\n":                                  "golyze.yaml:2: golyze/suppression-reason" + none,
		"rules:\n  local/old: { level: error, fix: always }\n":                                                  `golyze.yaml:2: rules: local/old: unknown fix "always" (want safe or suggestion)`,
		"rules:\n  local/old: { level: error, fix: }\n":                                                         `golyze.yaml:2: rules: local/old: unknown fix "" (want safe or suggestion)`,
		"overrides:\n  - files: [\"**\"]\n    rules:\n      local/old: { level: error, fix: { edit: safe } }\n": `golyze.yaml:4: rules: local/old: unknown fix "" (want safe or suggestion)`,
	} {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{"golyze.yaml": yaml, ".golyze/rules/pat.yaml": "message: m\nhint: h\npattern: time.Now()\n"})
		c, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err == nil {
			_, err = Checks(c)
		}
		got := ""
		if err != nil {
			got = strings.TrimPrefix(err.Error(), dir+string(filepath.Separator))
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", yaml, got, want)
		}
	}
}
