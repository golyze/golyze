package engine

import (
	"flag"
	"fmt"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/linters"
	"github.com/golyze/golyze/internal/report"
	"github.com/golyze/golyze/internal/suppress"
)

var update = flag.Bool("update", false, "write the golden files of testdata")

// foreignFindings are the findings in testdata/foreign, which has a directory
// for each reader of suppression comments. Under "" are those that no comment
// hides, and under a reader those that its comments hide.
var foreignFindings = map[string][]string{
	"": {
		"contextcheck/b.go:7:6",
		"exhaustive/a.go:32:2",
		"exhaustive/b.go:14:2", // enforced by a comment
		"exhaustruct/a.go:10:23",
		"ginkgolinter/a.go:8:2",
		"gocognit/a.go:11:1",
		"godoclint/a.go:13:1",
		"godoclint/twice.go:5:1", // names max-len, and what follows is no comment of its own
		"gosec/a.go:18:11",
		"makezero/a.go:6:6",
		"nilerr/a.go:9:3",
		"nolint/a.go:8:11",
		"revive/a.go:8:6",
		"unused/a.go:8:6",
		"unused/a.go:11:6", // //lint:ignore for staticcheck, which golyze never honored
	},
	suppress.Nolint: {"nolint/a.go:6:11", "nolint/a.go:7:11", "nolint/a.go:13:11"},
	// The comment stands in another file than the finding.
	"contextcheck":   {"contextcheck/b.go:6:7"},
	"exhaustive":     {"exhaustive/a.go:11:13", "exhaustive/a.go:16:11", "exhaustive/a.go:23:2", "exhaustive/a.go:28:2"},
	"exhaustruct":    {"exhaustruct/a.go:6:9", "exhaustruct/a.go:9:7"},
	"exhaustruct_v5": {"exhaustruct_v5/a.go:11:9", "exhaustruct_v5/a.go:16:7", "exhaustruct_v5/a.go:17:7", "exhaustruct_v5/a.go:18:7", "exhaustruct_v5/a.go:19:18"},
	"ginkgolinter":   {"ginkgolinter/a.go:7:2", "ginkgolinter/file.go:7:2"},
	"gocognit":       {"gocognit/a.go:4:1"},
	"gocyclo":        {"gocyclo/a.go:4:1", "gocyclo/a.go:13:9"},
	"godoclint":      {"godoclint/a.go:3:1", "godoclint/a.go:8:1", "godoclint/file.go:5:1"},
	"gosec":          {"gosec/a.go:6:12", "gosec/a.go:10:11", "gosec/a.go:14:29", "gosec/a.go:27:9"},
	"iface":          {"iface/a.go:3:6", "iface/a.go:6:6", "iface/a.go:10:2", "iface/a.go:15:2", "iface/a.go:16:2", "iface/a.go:22:3"},
	"makezero":       {"makezero/a.go:5:6"},
	"nilerr":         {"nilerr/a.go:6:3"},
	"revive":         {"revive/a.go:4:6", "revive/a.go:10:6", "revive/a.go:13:6", "revive/a.go:15:1", "revive/a.go:16:16"},
	"unused":         {"unused/a.go:4:6", "unused/a.go:6:6", "unused/file.go:5:6"},
}

// TestForeignBesideAnother: exhaustruct_v5 keeps the first of two directives
// for a line, so one that is not honored must not displace the other.
func TestForeignBesideAnother(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  exhaustruct_v5/missing-struct-fields: { level: error, options: { explicit-mode: true } }\n",
		"a.go":        "package m\n\ntype T struct{ A, B int }\n\n//exhaustruct:ignore\nvar x = T{A: 1} //exhaustruct:enforce\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Issues) != 1 || res.Issues[0].Text != "m.T is missing field B" {
		t.Errorf("got %+v", res.Issues)
	}
}

// TestForeignKeepsOthers: a comment that is not honored for its ignore still
// makes optional what it says is, in a package that another one imports.
func TestForeignKeepsOthers(t *testing.T) {
	want := []string{"dep.T is missing field B"}
	got := lintExhaustruct(t, map[string]string{
		"dep/dep.go": "package dep\n\n//exhaustruct:ignore,optional\ntype T struct {\n\tA int\n\tB int //exhaustruct:enforce\n}\n",
		"a.go":       "package m\n\nimport \"example.com/m/dep\"\n\nvar x = dep.T{}\n",
	}, nil)
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestForeignMistakes: a mistake in a directive that is not honored is reported
// all the same, and the directive still hides nothing.
func TestForeignMistakes(t *testing.T) {
	for _, tc := range []struct{ comment, mistake string }{
		{"//exhaustruct:ignore, optional", "directive after a space is not read"},
		{"//exhaustruct:ignore,ignore", "duplicate directives"},
		{"//exhaustruct:ignore,ignore,optional", "duplicate directives"},
		{"//exhaustruct:ignore,bogus", "unknown directive"},
	} {
		got := lintExhaustruct(t, map[string]string{
			"a.go": "package m\n\ntype T struct{ A int }\n\nvar x = T{\n} " + tc.comment + "\n",
		}, nil)
		// Optional says nothing about a literal.
		if len(got) != 2 || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, tc.mistake) }) || !slices.Contains(got, "m.T is missing field A") {
			t.Errorf("%s: got %q, want %q and the missing field", tc.comment, got, tc.mistake)
		}
	}
}

// TestOverlayDirective: exhaustruct_v5 reads the directives of an imported
// package from the contents that its files have in the run.
func TestOverlayDirective(t *testing.T) {
	const plain = "package dep\n\ntype T struct {\n\tA int\n\tB int\n}\n"
	files := map[string]string{
		"dep/dep.go": plain,
		"a.go":       "package m\n\nimport \"example.com/m/dep\"\n\nvar x = dep.T{A: 1}\n",
	}
	overlay := map[string]string{"dep/dep.go": strings.Replace(plain, "B int", "B int //exhaustruct:optional", 1)}
	if got := lintExhaustruct(t, files, overlay); len(got) != 0 {
		t.Errorf("with the overlay: got %q, want none", got)
	}
}

// lintExhaustruct returns what exhaustruct_v5 reports in a module with the
// overlay, after a run on the disk and before another, which must report the
// same and something, all with one cache. Without an overlay it runs once.
func lintExhaustruct(t *testing.T, files, overlay map[string]string) []string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tree := map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  exhaustruct_v5/missing-struct-fields: error\n",
	}
	maps.Copy(tree, files)
	writeTree(t, dir, tree)
	cacheDir := t.TempDir()
	run := func(overlay map[string]string) []string {
		t.Helper()
		cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
		if err != nil {
			t.Fatal(err)
		}
		replaced := map[string][]byte{}
		for name, content := range overlay {
			replaced[filepath.Join(dir, name)] = []byte(content)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, Edited: replaced})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Errors) > 0 {
			t.Fatal(res.Errors)
		}
		var out []string
		for _, is := range res.Issues {
			out = append(out, is.Text)
		}
		return out
	}
	disk := run(nil)
	if overlay == nil {
		return disk
	}
	with := run(overlay)
	if after := run(nil); len(disk) == 0 || !slices.Equal(disk, after) {
		t.Errorf("on disk: %q before the overlay, %q after it", disk, after)
	}
	return with
}

// TestForeign lints testdata/foreign with and without honoring the comments,
// with one cache for all runs.
func TestForeign(t *testing.T) {
	// godoclint checks only files below the working directory.
	dir, err := filepath.Abs("testdata/foreign")
	if err != nil {
		t.Fatal(err)
	}
	yaml, err := os.ReadFile(filepath.Join(dir, "golyze.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	yaml = append(yaml, "rules:\n  golyze/foreign-suppression: warning\n"...)
	cacheDir := t.TempDir()
	run := func(honor bool) (map[string]string, []string) {
		t.Helper()
		cfg, err := config.Parse(filepath.Join(dir, "golyze.yaml"), yaml, Presets)
		if err != nil {
			t.Fatal(err)
		}
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, HonorForeign: honor})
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
	var all []string
	for _, reader := range slices.Concat([]string{""}, suppress.Readers()) {
		if len(foreignFindings[reader]) == 0 {
			t.Errorf("testdata/foreign has nothing that the comments of %s hide", reader)
		}
		all = append(all, foreignFindings[reader]...)
	}
	for _, honor := range []bool{false, true, false, true} {
		got, comments := run(honor)
		want := slices.Clone(all)
		if honor {
			want = slices.Clone(foreignFindings[""])
		}
		for _, at := range want {
			if _, ok := got[at]; !ok {
				t.Errorf("honor %v: no finding at %s", honor, at)
			}
			delete(got, at)
		}
		for _, at := range slices.Sorted(maps.Keys(got)) {
			t.Errorf("honor %v: unexpected finding at %s: %s", honor, at, got[at])
		}
		text := strings.Join(comments, "")
		if honor {
			if text != "" {
				t.Errorf("comments reported though they are honored:\n%s", text)
			}
			continue
		}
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
}

func TestForeignSuppression(t *testing.T) {
	useIdentRules(t)
	const (
		on      = "  golyze/foreign-suppression: error\n"
		rule    = "golyze/foreign-suppression golyze does not honor "
		nothing = "<rule> <reason>"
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
				"all.go:3:22 " + rule + "//nolint; write //golyze:ignore local/bad,local/worse",
				"apart.go:1:1 " + rule + "//nolint; write //golyze:ignore-file " + nothing,
				"apart.go:5:5 local/bad bad8",
				"below.go:3:1 " + rule + "//nolint; write //golyze:ignore local/bad",
				"below.go:5:2 local/bad bad4",
				"below.go:6:2 local/bad bad5",
				"below.go:9:5 local/worse worse5",
				"clause.go:1:11 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"doc.go:3:1 " + rule + "//nolint; write //golyze:ignore-file local/bad",
				"doc.go:6:5 local/bad bad7",
				"hidden.go:4:14 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"nocode.go:3:1 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"nocode.go:5:5 local/bad bad3",
				"none.go:3:11 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"other.go:3:14 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"other.go:3:5 local/bad bad2",
				"wide.go:3:1 " + rule + "//lint:file-ignore; write //golyze:ignore-file " + nothing + " above the package clause",
				"wide.go:5:5 local/bad bad9",
			},
		},
		"allowed": {
			yaml: "  golyze/foreign-suppression: { level: warning, options: { allow: [nolint, nosec] } }\noverrides:\n  - files: [b.go]\n    rules:\n      golyze/foreign-suppression: { level: error, options: { allow: [lint] } }\n  - files: [c.go]\n    rules:\n      golyze/foreign-suppression: off\n",
			files: map[string]string{
				"a.go": "package m\n\nvar bad1 int //nolint:local\n\n//lint:ignore SA1019 why\nvar a int // #nosec\n",
				"b.go": "package m\n\nvar bad2 int //nolint:local\n\n//lint:ignore SA1019 why\nvar b int // #nosec\n",
				"c.go": "package m\n\nvar bad3 int //nolint:local\n",
			},
			want: []string{
				"a.go:3:5 local/bad bad1",
				"a.go:5:1 " + rule + "//lint:ignore; write //golyze:ignore " + nothing,
				"b.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad",
				"b.go:3:5 local/bad bad2",
				"b.go:6:11 " + rule + "#nosec; write //golyze:ignore " + nothing,
				"c.go:3:5 local/bad bad3",
			},
		},
		"reasons required": {
			yaml:  on + "  golyze/suppression-reason: error\n",
			files: map[string]string{"a.go": "package m\n\nvar bad1 int //nolint:local\n"},
			want: []string{
				"a.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad <reason>",
				"a.go:3:5 local/bad bad1",
			},
		},
		"allowed beside another": {
			yaml: "  golyze/foreign-suppression: { level: error, options: { allow: [nolint, godoclint, ginkgo-linter] } }\n",
			files: map[string]string{
				"a.go": "package m\n\n/* #nosec\n ginkgo-linter:ignore-len-assert-warning */\nvar a int //nolint:local //godoclint:disable max-len\n",
				"b.go": "package m\n\n//lint:ignore SA1019 why //nolint\nvar b int\n",
				"c.go": "package m\n\n//lint:ignore SA1019 why //godoclint:disable\nvar c int\n",
			},
			want: []string{
				"a.go:3:1 " + rule + "#nosec; write //golyze:ignore " + nothing,
				"b.go:3:1 " + rule + "//lint:ignore; write //golyze:ignore " + nothing,
				"c.go:3:1 " + rule + "//lint:ignore; write //golyze:ignore " + nothing,
			},
		},
		"nosec turned off": {
			yaml:  "  gosec/G304: { level: error, options: { config: { global: { nosec: true } } } }\n" + on,
			files: map[string]string{"a.go": "package m\n\nvar a int // #nosec G304\n\n// #true\nvar b int\n"},
			want:  []string{"a.go:3:11 " + rule + "#nosec; write //golyze:ignore " + nothing},
		},
		"tag of an override": {
			yaml:  "  gosec/G304: error\n" + on + "overrides:\n  - files: [a.go]\n    rules:\n      gosec/G304: { level: error, options: { config: { global: { \"#nosec\": \"#ours\" } } } }\n",
			files: map[string]string{"a.go": "package m\n\nvar a int // #ours G304\n\nvar c int // #nosec\n", "b.go": "package m\n\nvar b int // #ours G304\n"},
			want: []string{
				"a.go:3:11 " + rule + "#ours; write //golyze:ignore " + nothing,
				"a.go:5:11 " + rule + "#nosec; write //golyze:ignore " + nothing,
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
				"a.go:3:17 " + rule + "//nolint; write //golyze:ignore local/intest",
				"a.go:3:5 local/intest intest1",
				"a_test.go:3:14 " + rule + "//nolint; write //golyze:ignore local/bad",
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
				"a.go:3:18 " + rule + "//nolint; write //golyze:ignore " + nothing,
				"b/b.go:5:6 golyze/syntax expected 'IDENT', found '{'",
			},
		},
		"moved by a line directive": {
			yaml:  on,
			files: map[string]string{"a.go": "package m\n\n//line b.go:50\n\nvar bad1 int //nolint:local\n"},
			want: []string{
				"a.go:5:14 " + rule + "//nolint; write //golyze:ignore local/bad",
				"b.go:51:0 local/bad bad1",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "golyze.yaml": identRules + tc.yaml})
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

// The nearest golyze.yaml of a file sets the rule and what it allows.
func TestForeignSuppressionOfNestedConfigurations(t *testing.T) {
	const src = "package x\n\nvar a int //nolint\n\nvar b int // #nosec\n"
	n := newNestedTree(t, map[string]string{
		"golyze.yaml":         "rules: { golyze/foreign-suppression: error }\n",
		"a.go":                src,
		"allows/golyze.yaml":  "rules: { golyze/foreign-suppression: { level: warning, options: { allow: [nolint] } } }\n",
		"allows/a.go":         src,
		"without/golyze.yaml": "rules: { errcheck/unchecked-error: error }\n",
		"without/a.go":        src,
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

// Every comment that lint directives and one line share is reported.
func TestForeignSuppressionsOnOneLine(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "extends: [\"golyze:recommended\"]\nrules: { gosec/G304: error, gosec/G104: error, errcheck/unchecked-error: error }\n",
		"a.go":        "package m\n\nimport \"os\"\n\n// F is exported.\nfunc F(p string) {\n\tos.Open(p) /* #nosec G304 */ //nolint:errcheck\n}\n",
	})
	got, _ := lintTree(t, dir, "")
	want := []string{
		"a.go:7:13 golyze/foreign-suppression golyze does not honor #nosec; write //golyze:ignore gosec/G304",
		"a.go:7:31 golyze/foreign-suppression golyze does not honor //nolint; write //golyze:ignore errcheck/unchecked-error",
	}
	got = slices.DeleteFunc(got, func(s string) bool { return !strings.Contains(s, "golyze/foreign-suppression") })
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// godoclint searches the text of a file, where a string can look like a comment
// that stands on its own.
func TestGodoclintCommentInString(t *testing.T) {
	// It checks only files below the working directory.
	dir, err := os.MkdirTemp("testdata", "module")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules: { godoclint/start-with-name: error }\n",
		"a.go":        "package m\n\nconst text = `\n//godoclint:disable\n\n`\n\n// Does something.\nfunc F() {}\n",
	})
	got, _ := lintTree(t, dir, "")
	if len(got) != 1 || !strings.Contains(got[0], "godoclint/start-with-name") {
		t.Errorf("got %q", got)
	}
}

// The //nolint that hides a finding can be in the file that a //line directive
// names. A run that honors it must leave nothing for one that does not.
func TestHonoredNolintInNamedFile(t *testing.T) {
	useIdentRules(t)
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": identRules,
		"a.go":        "package m\n\n//line b.go:5\nvar bad1 int\n",
		"b.go":        "//go:build never\n\npackage m\n\nvar bad1 int //nolint\n",
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	for _, honor := range []bool{true, false} {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, HonorForeign: honor})
		if err != nil {
			t.Fatal(err)
		}
		if found := len(res.Issues) > 0; found == honor {
			t.Errorf("honor %v: %+v", honor, res.Issues)
		}
	}
}

// A run that honors the comments reports none, so a suppression of the rule is
// not unused because of that. One that does not still says when it is.
func TestForeignSuppressionWhenHonored(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	const suppressed = "//golyze:ignore golyze/foreign-suppression another tool reads it\n"
	writeTree(t, dir, map[string]string{
		"go.mod":   "module example.com/m\n\ngo 1.27\n",
		"a/a.go":   "package a\n\n" + suppressed + "var a int //nolint\n",
		"b/b.go":   "package b\n\n" + suppressed + "var b int\n",
		"b/doc.go": "package b\n",
	})
	cfg, err := config.Parse(filepath.Join(dir, "golyze.yaml"), []byte("rules: { golyze/foreign-suppression: error, golyze/unused-suppression: error }\n"), Presets)
	if err != nil {
		t.Fatal(err)
	}
	for _, honor := range []bool{true, false, true} {
		res, err := Run(Options{Dir: dir, Patterns: []string{"./..."}, Config: cfg, CacheDir: cacheDir, HonorForeign: honor})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, is := range res.Issues {
			got = append(got, filepath.Base(is.Pos.Filename)+" "+is.Rule)
		}
		want := []string{"b.go golyze/unused-suppression"}
		if honor {
			want = nil
		}
		if !slices.Equal(got, want) {
			t.Errorf("honor %v: got %q, want %q", honor, got, want)
		}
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
	cfg, err := config.Parse(filepath.Join(dir, "golyze.yaml"), []byte("rules: { golyze/foreign-suppression: error }\n"), Presets)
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
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": identRules + "  golyze/foreign-suppression: error\n",
		"a.go":        "package m\n\n// int one(void) { return 1; }\nimport \"C\"\n\nvar bad1 = C.one() //nolint:local\n",
	})
	got, _ := lintTree(t, dir, "")
	want := []string{
		"a.go:6:20 golyze/foreign-suppression golyze does not honor //nolint; write //golyze:ignore local/bad",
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
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"golyze.yaml": "rules:\n  godot/comment-period: { level: error, options: { scope: all } }\n  lll/long-line: { level: error, options: { line-length: 40 } }\n  revive/exported: error\n  golyze/foreign-suppression: error\n  exhaustruct_v5/missing-struct-fields: error\n  whitespace/unnecessary-newline: error\n",
		"a.go": `// Package a is a.
package a

//nolint
func a() {}

//nolint
func Exported() {}

// t is t.
type t struct {
	// A is a.
	//nolint
	A int
}

//nolint
//nolint
func b() {}

//nolint
func c() {} //nolint

/*exhaustruct:ignore*/ var d = struct{ A, B int }{A: 1}

//nolint
func longNameThatGoesPastTheLineLimit() {} //nolint

func e() { //nolint

	a()
}
`,
	})
	cfg, err := config.Load(filepath.Join(dir, "golyze.yaml"), Presets)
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
			_, write, _ := strings.Cut(is.Text, "; write ")
			got = append(got, fmt.Sprintf("%d %s", is.Pos.Line, strings.TrimSuffix(write, " <reason>")))
		}
	}
	const none, long = "//golyze:ignore <rule>", "//golyze:ignore lll/long-line"
	want := []string{
		"4 " + none, "7 //golyze:ignore revive/exported", "13 " + none, "17 " + none, "18 " + none,
		"21 " + none, "22 " + none, "24 //golyze:ignore exhaustruct_v5/missing-struct-fields",
		"26 " + long, "27 " + long, "29 //golyze:ignore whitespace/unnecessary-newline",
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
	for linter, about := range map[string]bool{"godot": true, "local": false} {
		if got := fc.about(report.Issue{Linter: linter, Rule: linter + "/x", Pos: at}); got != about {
			t.Errorf("%s: about = %v", linter, got)
		}
	}
}
