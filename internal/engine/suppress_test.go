package engine

import (
	"go/ast"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// identRule reports the identifiers that start with prefix, in packages that
// when allows.
func identRule(name, prefix string, when func(*analysis.Pass) bool) *analysis.Analyzer {
	return &analysis.Analyzer{Name: name, Doc: name, Run: func(pass *analysis.Pass) (any, error) {
		if !when(pass) {
			return nil, nil
		}
		for _, f := range pass.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && strings.HasPrefix(id.Name, prefix) {
					pass.Reportf(id.Pos(), "%s", id.Name)
				}
				return true
			})
		}
		return nil, nil
	}}
}

// useIdentRules sets the Go rules local/bad, local/worse, and local/intest,
// which reports only while a package is analyzed with its tests.
func useIdentRules(t *testing.T) {
	always := func(*analysis.Pass) bool { return true }
	withTests := func(pass *analysis.Pass) bool {
		return slices.ContainsFunc(pass.Files, func(f *ast.File) bool {
			return strings.HasSuffix(pass.Fset.File(f.Pos()).Name(), "_test.go")
		})
	}
	GoRules, IsWorker = []*analysis.Analyzer{identRule("bad", "bad", always), identRule("worse", "worse", always), identRule("intest", "intest", withTests)}, true
	t.Cleanup(func() { GoRules, IsWorker = nil, false })
}

const (
	identRules = "rules:\n  local/bad: error\n  local/worse: error\n  local/intest: error\n"
	unusedOn   = "  golyze/unused-suppression: warning\n"
	reasonOn   = "  golyze/suppression-reason: warning\n"
	void       = "; this comment suppresses nothing"
	invalid    = "golyze/invalid-suppression "
)

func TestSuppressions(t *testing.T) {
	useIdentRules(t)
	for name, tc := range map[string]struct {
		yaml  string // added to identRules
		files map[string]string
		want  []string
	}{
		"no configuration for the comments": {
			files: map[string]string{"a.go": "package m\n\n//golyze:ignore local/bad\nvar bad1 int\n\nvar bad2 int //golyze:ignore local/bad\n\n//golyze:ignore local/bad\nvar fine int\n"},
		},
		"another rule stays, and is not hidden by the suppressed one": {
			files: map[string]string{"a.go": "package m\n\nvar bad1, worse1 int //golyze:ignore local/bad\n"},
			want:  []string{"a.go:3:11 local/worse worse1"},
		},
		"file": {
			files: map[string]string{"a.go": "//golyze:ignore-file local/bad\npackage m\n\nvar bad1 int\n\nvar worse1 int\n", "b.go": "package m\n\nvar bad2 int\n"},
			want:  []string{"a.go:6:5 local/worse worse1", "b.go:3:5 local/bad bad2"},
		},
		"mistakes": {
			files: map[string]string{
				"space.go":   "package m\n\nvar bad1 int // golyze:ignore local/bad\n",
				"none.go":    "package m\n\nvar bad2 int //golyze:ignore\n",
				"empty.go":   "package m\n\nvar bad3 int //golyze:ignore local/bad,,local/worse\n",
				"unknown.go": "package m\n\nvar bad4 int //golyze:ignore local/bad,govet/prinft,local/nosuch\n",
				"never.go":   "package m\n\nvar bad5 int //golyze:ignore local/bad,golyze/typecheck,golyze/syntax,golyze/unused-suppression\n",
				"nocode.go":  "package m\n\n//golyze:ignore local/bad\n\nvar bad6 int\n",
				"above.go":   "//golyze:ignore local/bad\npackage m\n\nvar bad7 int\n",
				"after.go":   "package m\n\n//golyze:ignore-file local/bad\nvar bad8 int\n",
				"list.go":    "package m\n\nvar bad9, worse9 int //golyze:ignore local/bad, local/worse\n",
			},
			want: []string{
				"above.go:1:1 " + invalid + "//golyze:ignore above the package clause covers no code (did you mean //golyze:ignore-file?)" + void,
				"above.go:4:5 local/bad bad7",
				"after.go:3:1 " + invalid + "//golyze:ignore-file must come before the package clause" + void,
				"after.go:4:5 local/bad bad8",
				"empty.go:3:14 " + invalid + `empty rule ID in "local/bad,,local/worse"` + void,
				"empty.go:3:5 local/bad bad3",
				"list.go:3:11 local/worse worse9",
				"never.go:3:14 " + invalid + "golyze/syntax cannot be suppressed" + void,
				"never.go:3:14 " + invalid + "golyze/typecheck cannot be suppressed" + void,
				"never.go:3:14 " + invalid + "golyze/unused-suppression cannot be suppressed" + void,
				"never.go:3:5 local/bad bad5",
				"nocode.go:3:1 " + invalid + "no code starts on the next line (put the comment directly above the code, or at the end of its line)" + void,
				"nocode.go:5:5 local/bad bad6",
				"none.go:3:14 " + invalid + "no rule ID (write //golyze:ignore <linter>/<check>)" + void,
				"none.go:3:5 local/bad bad2",
				"space.go:3:14 " + invalid + "a space after // makes it an ordinary comment (write //golyze:ignore)" + void,
				"space.go:3:5 local/bad bad1",
				"unknown.go:3:14 " + invalid + `unknown rule "govet/prinft" (did you mean govet/printf?)` + void,
				"unknown.go:3:14 " + invalid + `unknown rule "local/nosuch"` + void,
				"unknown.go:3:5 local/bad bad4",
			},
		},
		"no comment hides findings about comments": {
			yaml: unusedOn + reasonOn,
			files: map[string]string{
				"a.go": "//golyze:ignore-file local/worse why\npackage m\n\n//golyze:ignore local/bad\nvar fine, worse1 int\n",
				"b.go": "package m\n\n//golyze:ignore nosuch/rule\nvar bad1 int\n",
			},
			want: []string{
				"a.go:4:1 golyze/suppression-reason this comment gives no reason; write why after the rule IDs",
				"a.go:4:17 golyze/unused-suppression local/bad suppresses nothing here; remove it",
				"b.go:3:1 " + invalid + `unknown linter "nosuch" in rule ID "nosuch/rule"` + void,
				"b.go:4:5 local/bad bad1",
			},
		},
		"unused": {
			yaml: unusedOn + "overrides:\n  - files: [off.go]\n    rules:\n      local/bad: off\n  - files: [quiet.go]\n    rules:\n      golyze/unused-suppression: off\nignores: [ignored.go]\n",
			files: map[string]string{
				"some.go":      "package m\n\n//golyze:ignore local/bad,local/worse,errcheck/unchecked-error why\nvar bad1 int\n",
				"off.go":       "package m\n\n//golyze:ignore local/bad\nvar bad2 int\n",
				"quiet.go":     "package m\n\n//golyze:ignore local/bad\nvar a int\n",
				"ignored.go":   "package m\n\n//golyze:ignore local/bad\nvar b int\n\n//golyze:ignore\nvar c int\n",
				"gen.go":       "// Code generated by x. DO NOT EDIT.\n\npackage m\n\n//golyze:ignore local/bad\nvar d int\n\n//golyze:ignore\nvar e int\n",
				"twice.go":     "package m\n\n//golyze:ignore local/bad\nvar bad3 int //golyze:ignore local/bad\n",
				"nolint.go":    "package m\n\n//golyze:ignore local/bad\nvar bad4 int //nolint:local\n",
				"wholefile.go": "//golyze:ignore-file local/worse\n\npackage m\n",
			},
			want: []string{
				"some.go:3:27 golyze/unused-suppression local/worse suppresses nothing here; remove it",
				"wholefile.go:1:22 golyze/unused-suppression local/worse suppresses nothing here; remove it",
			},
		},
		"needed only with the tests": {
			yaml: unusedOn,
			files: map[string]string{
				"a.go":      "package m\n\n//golyze:ignore local/intest\nvar intest1 int\n\n//golyze:ignore local/intest\nvar fine int\n",
				"a_test.go": "package m\n",
			},
			want: []string{"a.go:6:17 golyze/unused-suppression local/intest suppresses nothing here; remove it"},
		},
		"package that does not type-check": {
			yaml: unusedOn,
			files: map[string]string{
				"a.go":   "package m\n\n//golyze:ignore local/bad\nvar bad1 int\n\nvar x string = 1\n\n//golyze:ignore\nvar y int\n",
				"b/b.go": "package b\n\n//golyze:ignore local/bad\nvar fine int\n",
			},
			want: []string{
				"a.go:6:16 golyze/typecheck cannot use 1 (untyped int constant) as string value in variable declaration",
				"a.go:8:1 " + invalid + "no rule ID (write //golyze:ignore <linter>/<check>)" + void,
				"b/b.go:3:17 golyze/unused-suppression local/bad suppresses nothing here; remove it",
			},
		},
		"moved by a line directive": {
			yaml:  unusedOn,
			files: map[string]string{"a.go": "package m\n\n//line b.go:50\n\n//golyze:ignore local/bad\nvar bad1 int\n\nvar bad2 int\n"},
			want:  []string{"b.go:54:0 local/bad bad2"},
		},
		"reason": {
			yaml:  "  golyze/suppression-reason: { level: error, options: { pattern: \"#\\\\d+\" } }\n",
			files: map[string]string{"a.go": "package m\n\nvar bad1 int //golyze:ignore local/bad\nvar bad2 int //golyze:ignore local/bad later\nvar bad3 int //golyze:ignore local/bad see #12\n"},
			want: []string{
				"a.go:3:14 golyze/suppression-reason this comment gives no reason; write why after the rule IDs",
				`a.go:4:14 golyze/suppression-reason the reason "later" does not match the pattern "#\\d+"`,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": identRules + tc.yaml})
			writeTree(t, dir, tc.files)
			cacheDir := t.TempDir()
			for _, run := range []string{"cold", "unchanged"} {
				if got, _ := lintTree(t, dir, cacheDir); !slices.Equal(got, tc.want) {
					t.Errorf("%s: got\n%s\nwant\n%s", run, strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
				}
			}
		})
	}
}

// TestSuppressionsWithCgo checks comments in a file that golyze reads from
// cgo's output, whose lines differ, through a directory that is a symbolic
// link.
func TestSuppressionsWithCgo(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	useIdentRules(t)
	real := t.TempDir()
	dir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, dir); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": identRules + unusedOn,
		"a.go":        "package m\n\n// int one(void) { return 1; }\nimport \"C\"\n\n//golyze:ignore local/bad\nvar bad1 = C.one()\n\nvar bad2 = C.one()\n\n//golyze:ignore local/bad,local/worse\nvar bad3 = int(\n\tC.one(),\n)\n\n//golyze:ignore local/nosuch\nvar x int\n",
	})
	got, _ := lintTree(t, dir, "")
	for i, l := range got { // findings of the linters keep cgo's path
		got[i] = l[strings.LastIndex(l[:strings.Index(l, " ")], "/")+1:]
	}
	slices.Sort(got)
	want := []string{
		"a.go:11:27 golyze/unused-suppression local/worse suppresses nothing here; remove it",
		"a.go:16:1 " + invalid + `unknown rule "local/nosuch"` + void,
		"a.go:9:5 local/bad bad2",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestSuppressionEdits adds, changes and removes comments between runs that
// share a cache.
func TestSuppressionEdits(t *testing.T) {
	useIdentRules(t)
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": identRules + unusedOn,
		"a_test.go":   "package m\n",
		"b/b.go":      "package b\n\nimport \"example.com/m\"\n\nvar _ = m.A\n\n//golyze:ignore local/bad\nvar fine int\n",
	})
	for _, comment := range []string{"", "//golyze:ignore local/bad\n", "//golyze:ignore local/bad,local/intest\n", "//golyze:ignore local/bed\n", "//golyze:ignore local/intest\n", ""} {
		writeTree(t, dir, map[string]string{"a.go": "package m\n\nvar A int\n\n" + comment + "var bad1 int\n\nvar intest1 int\n"})
		fresh, _ := cachetest.Check(t, strconv.Quote(comment), cacheDir, func(cacheDir string) ([]string, string) { return lintTree(t, dir, cacheDir) })
		again, log := lintTree(t, dir, cacheDir)
		if diff := (cachetest.Runs{Cached: again, Fresh: fresh}).Diff(); diff != "" {
			t.Errorf("%q: the second run differs\n%s", comment, diff)
		}
		if !strings.Contains(log, "no change since the last run") {
			t.Errorf("%q: the second run was not one without changes:\n%s", comment, log)
		}
	}
}

// TestSuppressionOfLocalRules checks an ID under local/ against the rules as
// they appear, which no file of an earlier run shows.
func TestSuppressionOfLocalRules(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	unknown := []string{"a.go:3:1 " + invalid + `unknown rule "local/clock"` + void}
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  errcheck/unchecked-error: error\n",
		"a.go":        "package m\n\n//golyze:ignore local/clock\nvar x int\n",
	})
	check := func(when string, want []string) {
		t.Helper()
		if got, _ := lintTree(t, dir, cacheDir); !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", when, got, want)
		}
	}
	check("no rules", unknown)
	writeTree(t, dir, map[string]string{".golyze/rules/other.yaml": "message: m\nhint: h\npattern: time.Now()\n"})
	check("another rule", unknown)
	writeTree(t, dir, map[string]string{".golyze/rules/go.mod": "module r\n"})
	check("Go rules that are not built", nil)
	always := func(*analysis.Pass) bool { return true }
	GoRules, GoRuleModules, GoRuleCounts, IsWorker = []*analysis.Analyzer{identRule("r", "bad", always)}, []string{filepath.Join(dir, ".golyze", "rules")}, []int{1}, true
	t.Cleanup(func() { GoRules, GoRuleModules, GoRuleCounts, IsWorker = nil, nil, nil, false })
	other := t.TempDir()
	if got, _ := lintTree(t, dir, other); len(got) > 0 {
		t.Errorf("built with the Go rules, none of them on: got %q, want none", got)
	}
	writeTree(t, dir, map[string]string{"golyze.yaml": "rules:\n  local/r: error\n"})
	if got, _ := lintTree(t, dir, other); !slices.Equal(got, unknown) {
		t.Errorf("built with the Go rules: got %q, want %q", got, unknown)
	}
}

func TestSuppressionRulesInConfig(t *testing.T) {
	const always = "golyze/invalid-suppression cannot be set: it is always an error"
	for yaml, want := range map[string]string{
		"rules:\n  golyze/invalid-suppression: off\n":                                              always,
		"rules:\n  golyze/invalid-suppression: error\n":                                            always,
		"overrides:\n  - files: [\"**\"]\n    rules:\n      golyze/invalid-suppression: warning\n": always,
		"extends: [\"golyze:golyze/all\"]\n":                                                       "",
		"rules:\n  golyze/unused-suppression: { level: warning, options: { x: 1 } }\n":             `golyze/unused-suppression: unknown option "x" (the rule has no options)`,
		"rules:\n  golyze/suppression-reason: { level: warning, options: { pattern: \"(\" } }\n":   "golyze/suppression-reason: option \"pattern\": error parsing regexp: missing closing ): `(`",
		"rules:\n  golyze/suppression-reason: { level: warning, options: { pattern: x } }\n":       "",
		"rules:\n  golyze/foreign-suppression: { level: warning, options: { allow: [nosec] } }\n":  "",
		"rules:\n  golyze/foreign-suppression: { level: warning, options: { allow: [gosek] } }\n":  `golyze/foreign-suppression: option "allow": unknown comment "gosek" (have exhaustive, exhaustruct, ginkgo-linter, gocognit, gocyclo, godoclint, gosec, iface, lint, nolint, nosec, nozero, revive)`,
		"rules:\n  nolintlint/directive: error\n":                                                  `unknown rule "nolintlint/directive": it was removed; use golyze/unused-suppression and golyze/suppression-reason for the comments of golyze; run golyze migrate, which updates golyze.yaml and the comments`,
	} {
		dir := t.TempDir()
		writeTree(t, dir, map[string]string{"golyze.yaml": yaml})
		c, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err == nil {
			_, err = Checks(c)
		}
		got := ""
		if err != nil {
			got = err.Error()
			if place := filepath.Join(dir, "golyze.yaml:"); strings.HasPrefix(got, place) {
				_, got, _ = strings.Cut(got, ": ")
			}
		}
		if got != want {
			t.Errorf("%s: got %q, want %q", yaml, got, want)
		}
	}
	guarded := []string{"golyze/foreign-suppression", "golyze/missing-baseline", "golyze/new-suppression", "golyze/weakened-config"}
	for preset, want := range map[string][]string{"golyze:recommended": guarded, "golyze:golyze": guarded, config.NoFile: guarded[:1]} {
		rules, err := Presets(preset)
		if err != nil {
			t.Fatal(err)
		}
		maps.DeleteFunc(rules, func(id string, _ config.Rule) bool { return !strings.HasPrefix(id, "golyze/") })
		if got := slices.Sorted(maps.Keys(rules)); !slices.Equal(got, want) || rules[want[0]].Level != config.Error {
			t.Errorf("%q turns on %v", preset, rules)
		}
	}
}

// golyze/nil-wrap looks at code, so unlike golyze's rules about itself a comment
// suppresses it and it takes its turn in the one issue per line.
func TestNilWrapLikeAnyRule(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.24\n",
		"golyze.yaml": "rules:\n  golyze/nil-wrap: error\n  govet/printf: error\n",
		"a.go": `package m

import (
	"errors"
	"fmt"
)

func a() (error, error) {
	var err error
	//golyze:ignore golyze/nil-wrap tried
	first := fmt.Errorf("%w", err)
	second := fmt.Errorf("%d: %w", "x", err)
	third := fmt.Errorf("%w", err)
	return first, errors.Join(second, third)
}
`,
	})
	got, _ := lintTree(t, dir, "")
	// Line 12 has a finding of both rules and line 13 one of nil-wrap.
	if len(got) != 2 || !strings.HasPrefix(got[0], "a.go:12:") || !strings.HasPrefix(got[1], "a.go:13:") || !strings.Contains(got[1], " golyze/nil-wrap ") {
		t.Errorf("got %q, want one issue at line 12, and golyze/nil-wrap at line 13", got)
	}
}

// golyze/late-header reads the whole package for trailers, so a helper in a
// generated file declares them too.
func TestLateHeaderTrailerOfGeneratedFile(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.24\n",
		"golyze.yaml": "rules:\n  golyze/late-header: error\n",
		"a.go": `package m

import "net/http"

func a(w http.ResponseWriter) {
	declare(w)
	w.WriteHeader(200)
	w.Header().Set("X-Sum", "a")
	w.Header().Set("X-Other", "a")
}
`,
		"gen.go": `// Code generated by hand. DO NOT EDIT.

package m

import "net/http"

func declare(w http.ResponseWriter) { w.Header().Set("Trailer", "X-Sum") }
`,
	})
	got, _ := lintTree(t, dir, "")
	if len(got) != 1 || !strings.HasPrefix(got[0], "a.go:9:") {
		t.Errorf("got %q, want one issue at line 9", got)
	}
}
