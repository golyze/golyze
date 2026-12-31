package engine

import (
	"errors"
	"flag"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

var update = flag.Bool("update", false, "write the golden files of testdata")

// foreignFindings are the findings in testdata/foreign, which has a directory
// for each reader of suppression comments. Most are under a comment that hides
// them from the tool that reads it.
var foreignFindings = []string{
	"nolint/a.go:6:2", "nolint/a.go:7:2", "nolint/a.go:8:2", "nolint/a.go:13:2",
	"unused/a.go:4:6", "unused/a.go:6:6", "unused/a.go:8:6", "unused/a.go:11:6", "unused/file.go:5:6",
}

// TestForeign lints testdata/foreign without a cache entry, and again with them.
func TestForeign(t *testing.T) {
	dir, err := filepath.Abs("testdata/foreign")
	if err != nil {
		t.Fatal(err)
	}
	yaml, err := os.ReadFile(filepath.Join(dir, ".golyze.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml = append(yaml, "rules:\n  golyze/foreign-suppression: warning\n"...)
	cacheDir := t.TempDir()
	run := func() (map[string]string, []string) {
		t.Helper()
		cfg, err := config.Parse(filepath.Join(dir, ".golyze.yaml"), yaml, Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		found, comments := map[string]string{}, []string(nil)
		for _, is := range res.Issues {
			rel, _ := filepath.Rel(dir, is.Pos.Filename)
			at := fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), is.Pos.Line, is.Pos.Column)
			if is.Rule == linters.ForeignSuppression {
				comments = append(comments, at+" "+is.Text+"\n")
			} else {
				found[at] = is.Text
			}
		}
		return found, comments
	}
	for range 2 {
		got, comments := run()
		for _, at := range foreignFindings {
			if _, ok := got[at]; !ok {
				t.Errorf("no finding at %s", at)
			}
			delete(got, at)
		}
		for _, at := range slices.Sorted(maps.Keys(got)) {
			t.Errorf("unexpected finding at %s: %s", at, got[at])
		}
		text := strings.Join(comments, "")
		const golden = "testdata/foreign.txt"
		if *update {
			if err := os.WriteFile(golden, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if want, err := os.ReadFile(golden); err != nil || text != string(want) {
			t.Errorf("%s is not what golyze reports (%v):\n%s", golden, err, text)
		}
	}
	// The golden file has only those of nolint and unused, also with the others there.
	for _, reader := range suppress.Readers() {
		files, _ := filepath.Glob(filepath.Join(dir, reader, "*.go"))
		if !slices.ContainsFunc(files, func(file string) bool {
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(suppress.ParseForeign(f), func(c suppress.Foreign) bool { return c.Reader == reader })
		}) {
			t.Errorf("testdata/foreign has no comment of %s", reader)
		}
	}
}

func TestForeignSuppression(t *testing.T) {
	useIdentRules(t)
	GoRules = append(GoRules, identRule("Vet", "vet", func(*analysis.Pass) bool { return true }), identRule("gosec", "sec", func(*analysis.Pass) bool { return true }),
		identRule("contextcheck", "ctx", func(*analysis.Pass) bool { return true }), identRule("ireturn", "ret", func(*analysis.Pass) bool { return true }))
	const (
		kept     = "the repository runs no linter that reads it, such as golangci-lint"
		keptLint = "the repository runs no linter that reads it, such as staticcheck"
		on       = "  golyze/foreign-suppression: error\n"
		rule     = "golyze/foreign-suppression golyze does not honor "
		nothing  = "; this run has no error or warning that it is for; remove it if " + kept
		lints    = "; this run has no error or warning that it is for; remove it if " + keptLint
		then     = ", and remove this comment if " + kept
		noCode   = "; no code starts on the next line; remove it if " + kept
		stopped  = "; not every rule could run here: fix that first, then run golyze again to see what to do"
	)
	for name, tc := range map[string]struct {
		yaml  string // added to identRules
		files map[string]string
		want  []string
	}{
		"off": {
			files: map[string]string{"a.go": "package m\n\nvar bad1 int //nolint:local\n"},
			want:  []string{"a.go:3:5 local/bad bad1"},
		},
		"rules in its place": {
			yaml: on,
			files: map[string]string{
				"all.go":     "package m\n\nvar worse1, bad1 int //nolint\n",
				"other.go":   "package m\n\nvar bad2 int //nolint:errcheck,Govet\n",
				"none.go":    "package m\n\nvar a int //nolint:local\n",
				"nocode.go":  "package m\n\n//nolint:local\n\nvar bad3 int\n",
				"below.go":   "package m\n\n//nolint:local\nvar (\n\tbad4 int\n\tbad5 int\n)\n\nvar worse5 int\n",
				"hidden.go":  "package m\n\n//golyze:ignore local/bad why\nvar bad6 int //nolint:local\n",
				"doc.go":     "// Package m is documented.\n//\n//nolint:local\npackage m\n\nvar bad7 int\n",
				"apart.go":   "//nolint:local\n\npackage m\n\nvar bad8 int\n",
				"wide.go":    "package m\n\n//lint:file-ignore SA1019,ST* old\n\nvar bad9 int\n",
				"clause.go":  "package m //nolint:local\n",
				"enforce.go": "package m\n\n//exhaustive:enforce\n//revive:enable\n//exhaustruct:optional\nvar x int // see nolint\n",
			},
			want: []string{
				"all.go:3:13 local/bad bad1",
				"all.go:3:22 " + rule + "//nolint; write //golyze:ignore local/bad,local/worse" + then,
				"all.go:3:5 local/worse worse1",
				"apart.go:1:1 " + rule + "//nolint" + noCode,
				"apart.go:5:5 local/bad bad8",
				"below.go:3:1 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"below.go:5:2 local/bad bad4",
				"below.go:6:2 local/bad bad5",
				"below.go:9:5 local/worse worse5",
				"clause.go:1:11 " + rule + "//nolint" + nothing,
				"doc.go:3:1 " + rule + "//nolint; write //golyze:ignore-file local/bad" + then,
				"doc.go:6:5 local/bad bad7",
				"hidden.go:4:14 " + rule + "//nolint" + nothing,
				"nocode.go:3:1 " + rule + "//nolint" + noCode,
				"nocode.go:5:5 local/bad bad3",
				"none.go:3:11 " + rule + "//nolint" + nothing,
				"other.go:3:14 " + rule + "//nolint" + nothing,
				"other.go:3:5 local/bad bad2",
				"wide.go:3:1 " + rule + "//lint:file-ignore" + lints,
				"wide.go:5:5 local/bad bad9",
			},
		},
		"Go rules called like the linters": {
			yaml: "  local/Vet: warning\n  local/gosec: error\n" + on + "overrides:\n  - files: [shadow.go]\n    rules:\n      local/bad: shadow\n",
			files: map[string]string{
				"a.go":       "package m\n\nvar worse1, bad1 int //nolint:bad\n",
				"several.go": "package m\n\nvar worse2, bad2 int //nolint:Bad,worse,vet // why\n",
				"alias.go":   "package m\n\nvar vetted int //nolint:vet\n",
				"none.go":    "package m\n\nvar a int //nolint:bad\n\nvar bad3 int //nolint:ba\n",
				"body.go":    "package m\n\n//nolint:bad\nfunc f() {\n\tvar bad4 int\n\t_ = bad4 //nolint:bad\n}\n",
				"file.go":    "//nolint:bad\npackage m\n\nvar bad5 int\n",
				"shadow.go":  "package m\n\nvar bad6 int //nolint:bad\n",
				"own.go":     "package m\n\nvar sec1, bad7 int // #nosec G1\n",
			},
			want: []string{
				"a.go:3:13 local/bad bad1",
				"a.go:3:22 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"a.go:3:5 local/worse worse1",
				"alias.go:3:16 " + rule + "//nolint; write //golyze:ignore local/Vet" + then,
				"alias.go:3:5 local/Vet vetted",
				"body.go:3:1 " + rule + "//nolint; it is for findings inside the code below, so write //golyze:ignore local/bad at lines 5, 6" + then,
				"body.go:5:6 local/bad bad4",
				"body.go:6:11 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"body.go:6:6 local/bad bad4",
				"file.go:1:1 " + rule + "//nolint; write //golyze:ignore-file local/bad" + then,
				"file.go:4:5 local/bad bad5",
				"none.go:3:11 " + rule + "//nolint" + nothing,
				"none.go:5:14 " + rule + "//nolint" + nothing,
				"none.go:5:5 local/bad bad3",
				"own.go:3:11 local/bad bad7",
				"own.go:3:5 local/gosec sec1",
				"several.go:3:13 local/bad bad2",
				"several.go:3:22 " + rule + "//nolint; write //golyze:ignore local/bad,local/worse" + then,
				"several.go:3:5 local/worse worse2",
				"shadow.go:3:14 " + rule + "//nolint" + nothing,
				"shadow.go:3:5 local/bad bad6",
			},
		},
		"allowed": {
			yaml: "  golyze/foreign-suppression: { level: warning, options: { allow: [nolint] } }\noverrides:\n  - files: [b.go]\n    rules:\n      golyze/foreign-suppression: { level: error, options: { allow: [lint] } }\n  - files: [c.go]\n    rules:\n      golyze/foreign-suppression: off\n",
			files: map[string]string{
				"a.go": "package m\n\nvar bad1 int //nolint:local\n\n//lint:ignore SA1019 why\nvar a int // #nosec\n",
				"b.go": "package m\n\nvar bad2 int //nolint:local\n\n//lint:ignore SA1019 why\nvar b int // #nosec\n",
				"c.go": "package m\n\nvar bad3 int //nolint:local\n",
			},
			want: []string{
				"a.go:3:5 local/bad bad1",
				"a.go:5:1 " + rule + "//lint:ignore" + lints,
				"b.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"b.go:3:5 local/bad bad2",
				"c.go:3:5 local/bad bad3",
			},
		},
		"inside the code below": {
			yaml: on + "  golyze/suppression-reason: error\noverrides:\n  - files: [shadow.go]\n    rules:\n      local/bad: shadow\n",
			files: map[string]string{
				"several.go": "package m\n\n//nolint:local\nfunc f() {\n\ttype T struct{ bad1, worse1 int }\n\ttype worse2 int\n\ttype U struct{ bad2, worse3 int }\n}\n",
				"many.go":    "package m\n\n//nolint\nfunc g() {\n\ttype bad1 int\n\ttype bad2 int\n\ttype bad3 int\n\ttype bad4 int\n\ttype bad5 int\n\ttype bad6 int\n\ttype bad7 int\n}\n",
				"at.go":      "package m\n\n//nolint:local\nfunc badOne() {\n\ttype bad1 int\n}\n",
				"shadow.go":  "package m\n\n//nolint:local\nfunc h() {\n\ttype bad1 int\n}\n",
				"others.go":  "package m\n\n//nolint:errcheck\nfunc i() {\n\ttype bad1 int\n}\n",
				// Neither golangci-lint nor staticcheck takes these to be for the body.
				"notall.go": "package m\n\n//nolint:local\n//nolint:local\nfunc j() {\n\ttype bad1 int\n}\n\nfunc k() { //nolint:local\n\ttype bad2 int\n}\n\n//lint:ignore SA1019 why\nfunc l() {\n\ttype bad3 int\n}\n",
				"last.go":   "package m\n\n//nolint:local\nvar x int",
			},
			want: []string{
				"at.go:3:1 " + rule + "//nolint; write //golyze:ignore local/bad <reason>" + then,
				"at.go:4:6 local/bad badOne",
				"at.go:5:7 local/bad bad1",
				"last.go:3:1 " + rule + "//nolint" + nothing,
				"many.go:10:7 local/bad bad6",
				"many.go:11:7 local/bad bad7",
				"many.go:3:1 " + rule + "//nolint; it is for findings inside the code below, so write //golyze:ignore local/bad <reason> at lines 5, 6, 7, 8, 9, and likewise at 2 more lines" + then,
				"many.go:5:7 local/bad bad1",
				"many.go:6:7 local/bad bad2",
				"many.go:7:7 local/bad bad3",
				"many.go:8:7 local/bad bad4",
				"many.go:9:7 local/bad bad5",
				"notall.go:10:7 local/bad bad2",
				"notall.go:13:1 " + rule + "//lint:ignore" + lints,
				"notall.go:15:7 local/bad bad3",
				"notall.go:3:1 " + rule + "//nolint" + nothing,
				"notall.go:4:1 " + rule + "//nolint; it is for findings inside the code below, so write //golyze:ignore local/bad <reason> at line 6" + then,
				"notall.go:6:7 local/bad bad1",
				"notall.go:9:12 " + rule + "//nolint" + nothing,
				"others.go:3:1 " + rule + "//nolint" + nothing,
				"others.go:5:7 local/bad bad1",
				"several.go:3:1 " + rule + "//nolint; it is for findings inside the code below, so write //golyze:ignore local/bad,local/worse <reason> at lines 5, 7 and //golyze:ignore local/worse <reason> at line 6" + then,
				"several.go:5:17 local/bad bad1",
				"several.go:5:23 local/worse worse1",
				"several.go:6:7 local/worse worse2",
				"several.go:7:17 local/bad bad2",
				"several.go:7:23 local/worse worse3",
				"shadow.go:3:1 " + rule + "//nolint" + nothing,
				"shadow.go:5:7 local/bad bad1",
			},
		},
		"reasons required": {
			yaml:  on + "  golyze/suppression-reason: error\n",
			files: map[string]string{"a.go": "package m\n\nvar bad1 int //nolint:local\n"},
			want: []string{
				"a.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad <reason>" + then,
				"a.go:3:5 local/bad bad1",
			},
		},
		"read by analyzers": {
			yaml: on,
			files: map[string]string{
				"own.go":     "package m\n\n//exhaustive:ignore\nvar sec1 int // #nosec G304\n\n//lint:ignore nilerr why\nvar a int //nozero\n\n//revive:disable\n\nvar b int //permit:print\n",
				"nolint.go":  "package m\n\nvar c int //nolint:contextcheck\n\nvar d int //nolint:ContextCheck,ireturn\n",
				"norule.go":  "package m\n\nvar e int //nolint:errortype,nilaway\n",
				"all.go":     "package m\n\nvar f int //nolint\n",
				"beside.go":  "package m\n\nvar bad1 int //nolint:ireturn,bad\n\nvar g int //nolint:errcheck,ireturn,dupl\n",
				"lint.go":    "package m\n\n//lint:ignore SA1019,nilerr why\nvar h int\n",
				"nothing.go": "package m\n\n//lint:ignore\nvar i int\n",
			},
			want: []string{
				"all.go:3:11 " + rule + "//nolint" + nothing,
				"beside.go:3:14 " + rule + "//nolint for bad; write //golyze:ignore local/bad, and take bad out of this comment if " + kept,
				"beside.go:3:5 local/bad bad1",
				"beside.go:5:11 " + rule + "//nolint for errcheck,dupl; this run has no error or warning that it is for; take errcheck,dupl out of it if " + kept,
				"lint.go:3:1 " + rule + "//lint:ignore for SA1019; this run has no error or warning that it is for; take SA1019 out of it if " + keptLint,
				"norule.go:3:11 " + rule + "//nolint" + nothing,
				"nothing.go:3:1 " + rule + "//lint:ignore" + lints,
			},
		},
		"allowed beside another": {
			yaml: "  golyze/foreign-suppression: { level: error, options: { allow: [nolint] } }\n",
			files: map[string]string{
				"a.go": "package m\n\n/* #nosec\n ginkgo-linter:ignore-len-assert-warning */\nvar a int //nolint:local //godoclint:disable max-len\n",
				"b.go": "package m\n\n//lint:ignore SA1019 why //nolint\nvar b int\n",
				"c.go": "package m\n\n//lint:ignore SA1019 why //godoclint:disable\nvar c int\n",
			},
			want: []string{
				"b.go:3:1 " + rule + "//lint:ignore" + lints,
				"c.go:3:1 " + rule + "//lint:ignore" + lints,
			},
		},
		"suppressed": {
			yaml: on + unusedOn,
			files: map[string]string{
				"a.go": "package m\n\n//golyze:ignore golyze/foreign-suppression another tool reads it\nvar bad1 int //nolint:local\n",
				"b.go": "//golyze:ignore-file golyze/foreign-suppression another tool reads them\n\npackage m\n\nvar b int //nolint:local\n",
				"c.go": "package m\n\n//golyze:ignore golyze/foreign-suppression\n//nolint:local\nvar c int\n",
				"d.go": "package m\n\nvar d int //golyze:ignore golyze/foreign-suppression\n",
			},
			want: []string{
				"a.go:4:5 local/bad bad1",
				"d.go:3:27 golyze/unused-suppression golyze/foreign-suppression suppresses nothing here; remove it",
			},
		},
		"files without findings": {
			yaml: on + "ignores: [ignored.go]\n",
			files: map[string]string{
				"ignored.go": "package m\n\nvar a int //nolint\n",
				"gen.go":     "// Code generated by x. DO NOT EDIT.\n\npackage m\n\nvar b int //nolint\n",
			},
		},
		"with tests": {
			yaml: on,
			files: map[string]string{
				"a.go":      "package m\n\nvar intest1 int //nolint:local\n",
				"a_test.go": "package m\n\nvar bad1 int //nolint:local\n",
			},
			want: []string{
				"a.go:3:17 " + rule + "//nolint; write //golyze:ignore local/intest" + then,
				"a.go:3:5 local/intest intest1",
				"a_test.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"a_test.go:3:5 local/bad bad1",
			},
		},
		"code that does not compile": {
			yaml: on,
			files: map[string]string{
				"a.go":   "package m\n\nvar x string = 1 //nolint\n",
				"b/b.go": "package b\n\nvar x int //nolint\n\nfunc {\n",
			},
			want: []string{
				"a.go:3:16 golyze/typecheck cannot use 1 (untyped int constant) as string value in variable declaration",
				"a.go:3:18 " + rule + "//nolint" + stopped,
				"b/b.go:5:6 golyze/syntax expected 'IDENT', found '{'",
			},
		},
		"moved by a line directive": {
			yaml:  on,
			files: map[string]string{"a.go": "package m\n\n//line b.go:50\n\nvar bad1 int //nolint:local\n"},
			want: []string{
				"a.go:5:14 " + rule + "//nolint; write //golyze:ignore local/bad" + then,
				"b.go:51:0 local/bad bad1",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", ".golyze.yaml": identRules + tc.yaml})
			writeTree(t, dir, tc.files)
			cacheDir := t.TempDir()
			for _, run := range []string{"cold", "unchanged", "packages from the cache"} {
				if run == "packages from the cache" {
					writeTree(t, dir, map[string]string{"other/other.go": "package other\n"})
				}
				list, _ := lintTree(t, dir, cacheDir)
				got := strings.ReplaceAll(strings.Join(list, "\n"), dir+string(filepath.Separator), "")
				if want := strings.Join(tc.want, "\n"); got != want {
					t.Errorf("%s: got\n%s\nwant\n%s", run, got, want)
				}
			}
		})
	}
}

// The nearest .golyze.yaml of a file sets the rule and what it allows.
func TestForeignSuppressionOfNestedConfigurations(t *testing.T) {
	const src = "package x\n\nvar a int //nolint\n\n//lint:ignore SA1019 why\nvar b int\n"
	n := newNestedTree(t, map[string]string{
		".golyze.yaml":         "rules: { golyze/foreign-suppression: error }\n",
		"a.go":                 src,
		"allows/.golyze.yaml":  "rules: { golyze/foreign-suppression: { level: warning, options: { allow: [nolint] } } }\n",
		"allows/a.go":          src,
		"without/.golyze.yaml": "rules: { govet/assign: error }\n",
		"without/a.go":         src,
	})
	const rule = " golyze/foreign-suppression"
	n.want("nested", "a.go:3"+rule, "a.go:5"+rule, "allows/a.go:5"+rule)
	res, err := Run(Options{Dir: n.dir, Configs: config.Nearest(Presets), CacheDir: n.cache})
	if err != nil {
		t.Fatal(err)
	}
	for _, is := range res.Issues {
		if want := map[bool]string{true: "warning", false: "error"}[strings.Contains(is.Pos.Filename, "allows")]; is.Level != want {
			t.Errorf("%s has the level %s, want %s", is.Pos, is.Level, want)
		}
	}
}

// A comment of an analyzer before a //nolint on its line is not reported with it.
func TestForeignSuppressionBesideAnotherComment(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "extends: [\"golyze:recommended\"]\n",
		"a.go":         "package m\n\n// F is exported.\nfunc F(p string) {\n\tp = p /* #nosec G304 */ //nolint:govet\n}\n",
	})
	got, _ := lintTree(t, dir, "")
	want := []string{
		"a.go:5:26 golyze/foreign-suppression golyze does not honor //nolint; write //golyze:ignore govet/assign <reason>, and remove this comment if the repository runs no linter that reads it, such as golangci-lint",
	}
	got = slices.DeleteFunc(got, func(s string) bool { return !strings.Contains(s, "golyze/foreign-suppression") })
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A run of named files says nothing about the comments in the others.
func TestForeignSuppressionOfNamedFiles(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"a.go":   "package m\n\nvar a int //nolint\n",
		"b.go":   "package m\n\nvar b int //nolint\n",
	})
	cfg, err := config.Parse(filepath.Join(dir, ".golyze.yaml"), []byte("rules: { golyze/foreign-suppression: error }\n"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"a.go"}, Config: cfg, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || filepath.Base(res.Issues[0].Pos.Filename) != "a.go" {
		t.Errorf("got %v, want the comment in a.go", res.Issues)
	}
}

// cgo's output has other lines than the file it is made from.
func TestForeignSuppressionWithCgo(t *testing.T) {
	t.Setenv("CGO_ENABLED", "1")
	useIdentRules(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": identRules + "  golyze/foreign-suppression: error\n",
		"a.go":         "package m\n\n// int one(void) { return 1; }\nimport \"C\"\n\nvar bad1 = C.one() //nolint:local\n",
	})
	got, _ := lintTree(t, dir, "")
	want := []string{
		"a.go:6:20 golyze/foreign-suppression golyze does not honor //nolint; write //golyze:ignore local/bad, and remove this comment if the repository runs no linter that reads it, such as golangci-lint",
		"a.go:6:5 local/bad bad1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestForeignOwnFindings: the message does not name a rule for its findings
// about a comment of another tool, which are gone with the comment. A missing
// doc comment is still reported without one.
func TestForeignOwnFindings(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/ST1000: error\n  staticcheck/ST1020: error\n  unused/unused-object: error\n  golyze/foreign-suppression: error\n",
		"a.go": `//nolint
package a

//nolint
func Exported() {}

//nolint
//nolint
func b() {}

//nolint
func c() {} //nolint
`,
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range res.Issues {
		if is.Rule == linters.ForeignSuppression {
			write := strings.TrimPrefix(strings.TrimPrefix(is.Text, "golyze does not honor //nolint; "), "write ")
			write, _, _ = strings.Cut(write, ", and remove this comment")
			got = append(got, fmt.Sprintf("%d %s", is.Pos.Line, write))
		}
	}
	const none, unused = "this run has no error or warning that it is for; remove it if the repository runs no linter that reads it, such as golangci-lint", "//golyze:ignore unused/unused-object"
	want := []string{
		"1 //golyze:ignore-file staticcheck/ST1000,unused/unused-object", "4 " + none, "7 " + unused, "8 " + unused,
		"11 " + unused, "12 " + unused,
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestForeignFileStart: a Go rule reports at the start of a file about all of
// it, also where a comment of another tool stands.
func TestForeignFileStart(t *testing.T) {
	at := token.Position{Filename: "a.go", Line: 1, Column: 1}
	fc := foreignComment{Pos: at, Alone: true, End: report.End{Line: 1, Column: 9}}
	for linter, about := range map[string]bool{"staticcheck": true, "local": false} {
		if got := fc.about(report.Issue{Linter: linter, Rule: linter + "/x", Pos: at}); got != about {
			t.Errorf("%s: about = %v", linter, got)
		}
	}
}

// Where a rule that the comment is for failed, golyze does not know what it would
// have reported.
func TestForeignSuppressionOfAFailedRule(t *testing.T) {
	useIdentRules(t)
	GoRules = append(GoRules, &analysis.Analyzer{Name: "fails", Doc: "fails", Run: func(*analysis.Pass) (any, error) { return nil, errors.New("no") }})
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": identRules + "  local/fails: error\n  golyze/foreign-suppression: error\n",
		"a.go":         "package m\n\nvar a int //nolint:fails\n\nvar b int //nolint:dupl\n",
	})
	cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range res.Issues {
		got = append(got, fmt.Sprintf("%d %s", is.Pos.Line, is.Text))
	}
	want := []string{
		"3 golyze does not honor //nolint; not every rule could run here: fix that first, then run golyze again to see what to do",
		"5 golyze does not honor //nolint; this run has no error or warning that it is for; remove it if the repository runs no linter that reads it, such as golangci-lint",
	}
	if !slices.Equal(got, want) || len(res.Errors) == 0 {
		t.Errorf("got %q and the errors %v, want %q", got, res.Errors, want)
	}
}
