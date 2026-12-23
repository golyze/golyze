package migrate_test

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/config"
	"github.com/golyze/golyze/internal/engine"
	"github.com/golyze/golyze/internal/migrate"
)

// rewritten plans the comments of a module and checks what must hold for any:
// nothing on disk changes, and a run on the new files that ignores the comments
// of other tools finds what a run on the old ones does, but for the
// differences in want.
func rewritten(t *testing.T, dir, yaml string, want ...string) *migrate.Comments {
	t.Helper()
	lint := linter(t, dir)
	c, err := plan(t, yaml, lint)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, is := range c.Back {
		got = append(got, fmt.Sprintf("back %s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
	}
	for _, is := range c.Hidden {
		got = append(got, fmt.Sprintf("hidden %s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
	}
	for _, is := range c.New {
		got = append(got, fmt.Sprintf("new %s:%d %s", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule))
	}
	if !slices.Equal(got, want) {
		t.Errorf("differences %q, want %q", got, want)
	}

	// The same without the comparison's help: count by rule and file.
	count := func(l migrate.Lint) map[string]int {
		r, err := lint(l)
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, is := range r.All {
			n[filepath.Base(is.Pos.Filename)+" "+is.Rule+" "+is.Text]++
		}
		return n
	}
	before := count(migrate.Lint{YAML: []byte(yaml), HonorForeign: true})
	if after := count(migrate.Lint{YAML: []byte(yaml), Overlay: c.Files}); len(want) == 0 && !maps.Equal(before, after) {
		t.Errorf("findings before: %v\nafter: %v", before, after)
	}
	for path, src := range c.Files {
		old, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if f, err := format.Source(old); err == nil && bytes.Equal(f, old) {
			if f, err = format.Source(src); err != nil || !bytes.Equal(f, src) {
				t.Errorf("gofmt accepts %s only before (%v):\n%s", filepath.Base(path), err, src)
			}
		}
	}
	return c
}

type lintFunc = func(migrate.Lint) (*engine.Result, error)

func linter(t *testing.T, dir string) lintFunc {
	cacheDir := t.TempDir()
	return func(l migrate.Lint) (*engine.Result, error) {
		cfg, err := config.Parse(filepath.Join(dir, "golyze.yaml"), l.YAML, engine.Presets)
		if err != nil {
			return nil, err
		}
		return engine.Run(engine.Options{Dir: dir, Config: cfg, CacheDir: cacheDir, HonorForeign: l.HonorForeign, Overlay: l.Overlay})
	}
}

func plan(t *testing.T, yaml string, lint lintFunc) (*migrate.Comments, error) {
	t.Helper()
	cfg, err := config.Parse("golyze.yaml", []byte(yaml), engine.Presets)
	if err != nil {
		t.Fatal(err)
	}
	enabled := map[string]bool{}
	for _, id := range cfg.Enabled() {
		enabled[id] = true
	}
	return migrate.Rewrite([]byte(yaml), enabled, lint)
}

// changes lists the lines that differ, as diff prints them.
func changes(t *testing.T, dir string, c *migrate.Comments) string {
	t.Helper()
	var b strings.Builder
	for _, path := range slices.Sorted(func(yield func(string) bool) {
		for p := range c.Files {
			if !yield(p) {
				return
			}
		}
	}) {
		old, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(dir, path)
		fmt.Fprintf(&b, "== %s\n", filepath.ToSlash(rel))
		x, y := strings.Split(string(old), "\n"), strings.Split(string(c.Files[path]), "\n")
		for len(x) > 0 || len(y) > 0 {
			i, j := common(x, y)
			for _, l := range x[:i] {
				b.WriteString("-" + l + "\n")
			}
			for _, l := range y[:j] {
				b.WriteString("+" + l + "\n")
			}
			x, y = x[min(i+1, len(x)):], y[min(j+1, len(y)):]
		}
	}
	return b.String()
}

// common finds the closest pair of equal lines.
func common(x, y []string) (int, int) {
	for sum := 0; sum < len(x)+len(y); sum++ {
		for i := 0; i <= sum; i++ {
			if j := sum - i; i < len(x) && j < len(y) && x[i] == y[j] {
				return i, j
			}
		}
	}
	return len(x), len(y)
}

func commentNotes(list []migrate.CommentNote) []string {
	var out []string
	for _, n := range list {
		out = append(out, fmt.Sprintf("%s:%d %s: %s", filepath.Base(n.Pos.Filename), n.Pos.Line, n.Text, n.Why))
	}
	return out
}

// planned prints what becomes of a module's comments.
func planned(t *testing.T, dir string, c *migrate.Comments) string {
	t.Helper()
	out := changes(t, dir, c)
	for _, s := range []struct {
		title string
		list  []migrate.CommentNote
	}{{"left", c.Left}, {"dropped", c.Dropped}, {"removed", c.Removed}} {
		for _, n := range commentNotes(s.list) {
			out += s.title + " " + n + "\n"
		}
	}
	for _, is := range c.Assumed {
		out += fmt.Sprintf("assumed %s:%d %s\n", filepath.Base(is.Pos.Filename), is.Pos.Line, is.Rule)
	}
	return out
}

// golden compares with a file of testdata. With -update it writes the file.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", filepath.FromSlash(name))
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
	}
	if got != string(want) {
		t.Errorf("testdata/%s is not what migrate plans:\n%s", name, got)
	}
}

// inTree makes a directory below this one, because godoclint checks only files
// below the working directory.
func inTree(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("testdata", "module")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

// The module has every comment that a reader takes, next to findings that none
// hides.
func TestRewriteEveryReader(t *testing.T) {
	dir := inTree(t)
	if err := os.CopyFS(dir, os.DirFS("../engine/testdata/foreign")); err != nil {
		t.Fatal(err)
	}
	yaml, err := os.ReadFile(filepath.Join(dir, "golyze.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "readers.txt", planned(t, dir, rewritten(t, dir, string(yaml))))
}

// The comment of one file hides the finding in another too.
func TestRewritePackageDocumentation(t *testing.T) {
	dir := inTree(t)
	for name, content := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"a.go":   "// Package m is one.\n//\n//godoclint:disable single-pkg-doc\npackage m\n",
		"b.go":   "// Package m is another.\npackage m\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	golden(t, "rewrite/package-documentation.txt", planned(t, dir, rewritten(t, dir, "rules: { godoclint/single-pkg-doc: error }\n")))
}

func TestRewrite(t *testing.T) {
	const imports = "import (\n\t\"os\"\n)\n\n"
	for _, test := range []struct {
		name, yaml string
		files      map[string]string
		differ     []string
	}{
		{
			name:  "whole file",
			files: map[string]string{"a.go": "//go:build !never\n\n// Package m is documented.\n//\n//nolint:errcheck // a script\npackage m\n\nimport \"os\"\n\nfunc a() {\n\tos.Remove(\"a\")\n}\n"},
		},
		{
			name:  "without effect",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a() {\n\t//nolint:errcheck\n\n\tos.Remove(\"a\")\n}\n\nfunc b(p string) {\n\t//nolint:gocyclo\n\t//nolint:errcheck\n\tos.Remove(p)\n}\n\nfunc c() int {\n\tx := 1\n\t//lint:ignore SA4006 not honored\n\tx = 2\n\tx = 3\n\treturn x\n}\n"},
		},
		{
			name:  "names",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a(p string) (*os.File, error) {\n\tos.Remove(\"a\") //nolint:errcheck,nolintlint,staticcheck,made-up,gocyclo // why\n\tos.Remove(\"b\") //nolint:all // it is a test\n\tprintln()        //nolint:nolintlint\n\tprintln()        //nolint:staticcheck\n\tprintln()        //nolint\n\tprintln()        // #nosec G304\n\treturn os.Open(p) //nolint:gosec // #nosec G304 -- checked\n}\n"},
		},
		{
			name:  "taken lines",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // cleaning up\nfunc a() {\n\tos.Remove(\"a\") // removes a\n\tos.Remove(`b\n`)\n\tif true {\n\t\tos.Remove(`c\n`) // removes c\n\t}\n\tos.Remove(\"d\") //golyze:ignore gosec/G104 known\n\tos.Remove(\"e\") //nolint:errcheck\n}\n"},
		},
		{
			name:  "own scope is wider",
			yaml:  "rules: { revive/exported: error, revive/var-naming: error }\n",
			files: map[string]string{"a.go": "package m\n\n//revive:disable-next-line:var-naming\nfunc a_b(\n\tuser_id int,\n) {\n}\n\n//revive:disable:exported\ntype (\n\tT int\n\t//revive:enable:exported\n\tU int\n)\n"},
		},
		{
			name:  "redundant",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // all\nfunc a() {\n\tos.Remove(\"a\") //nolint:errcheck // one\n}\n"},
		},
		{
			name:  "carriage returns",
			files: map[string]string{"a.go": strings.ReplaceAll("package m\n\nimport \"os\"\n\n//nolint:errcheck // why\nfunc a() {\n\tos.Remove(\"a\")\n\tos.Remove(\"b\") // text\n}\n", "\n", "\r\n")},
		},
		{
			name: "not migrated files",
			yaml: "ignores: [\"skipped/**\"]\nrules: { errcheck/unchecked-error: error }\n",
			files: map[string]string{
				"a.go":         "// Code generated by x. DO NOT EDIT.\n\npackage m\n\nimport \"os\"\n\nfunc a() { os.Remove(\"a\") } //nolint:errcheck\n",
				"skipped/a.go": "package skipped\n\nimport \"os\"\n\nfunc a() { os.Remove(\"a\") } //nolint:errcheck\n",
			},
		},
		{
			name:   "line that gets too long",
			yaml:   "rules:\n  errcheck/unchecked-error: error\n  lll/long-line: { level: error, options: { line-length: 60 } }\n",
			files:  map[string]string{"a.go": "package m\n\nimport \"os\"\n\nfunc a() {\n\tos.Remove(\"a\") //nolint:errcheck // it may be missing\n}\n"},
			differ: []string{"new a.go:6 lll/long-line"},
		},
		{
			name:   "unused",
			yaml:   "rules: { errcheck/unchecked-error: error, golyze/unused-suppression: error, golyze/suppression-reason: error }\n",
			files:  map[string]string{"a.go": "package m\n\nfunc a() {} //nolint:errcheck // nothing\n\nfunc b() {} //nolint:gosec\n"},
			differ: []string{"new a.go:3 golyze/unused-suppression"},
		},
		{
			// Nothing tells what the comments hide where analyzers did not run.
			name: "not analyzed",
			yaml: "ignores: [\"**/broken.go\"]\nrules: { errcheck/unchecked-error: error }\n",
			files: map[string]string{
				"a.go":              "package m\n\n" + imports + "//nolint:errcheck\nfunc a() { os.Remove(\"a\") }\n",
				"dep/a.go":          "package dep\n\n" + imports + "//nolint:errcheck\nfunc a() { os.Remove(\"a\") }\n",
				"dep/broken.go":     "package dep\n\nvar X int = \"\"\n\nfunc {\n",
				"importer/a.go":     "package importer\n\nimport (\n\t\"os\"\n\n\t\"example.com/m/dep\"\n)\n\nvar _ = dep.X\n\n//nolint:errcheck\nfunc a() { os.Remove(\"a\") }\n",
				"typed/a.go":        "package typed\n\n" + imports + "//nolint:errcheck\nfunc a() { os.Remove(\"a\") }\n",
				"typed/broken.go":   "package typed\n\nvar x int = \"\"\n",
				"untouched/note.go": "package untouched\n",
			},
		},
		{
			name:  "reasons and other names",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // cleaning up\nfunc a(p string) {\n\tos.Remove(\"a\") //golyze:ignore gosec/G104 known\n\tos.Open(p)     // #nosec G304 -- checked\n}\n\nfunc b(p string) {\n\tos.Open(p)     // #nosec G304 //nolint:errcheck\n\tos.Remove(\"b\") //nolint:errcheck // nolint is fine here\n\tos.Remove(\"c\") //nolint:errcheck // nozero value\n\tos.Remove(\"d\") //nolint:errcheck // /etc/hosts is there\n}\n"},
		},
		{
			name:  "reasons of two comments",
			yaml:  "rules: { errcheck/unchecked-error: error, gosec/G104: error, revive/exported: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // best effort\nfunc a() {\n\tos.Remove(\"a\") //nolint:gosec // a constant\n}\n\n//nolint:revive // named by a tool\n//revive:disable:exported not for others\nfunc B() {\n}\n\n//revive:enable:exported\n"},
		},
		{
			name:  "one comment for two linters",
			yaml:  "rules: { unused/unused-object: error, nilerr/nil-error-return: error, gosec/G304: error, contextcheck/non-inherited-context: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//lint:ignore nilerr,U1000 for later\nfunc a() {}\n\nfunc B(p string) (*os.File, error) {\n\treturn os.Open(p) //nolint:contextcheck,gosec // #nosec G304\n}\n"},
		},
		{
			name:  "inside a call",
			yaml:  "rules: { gosec/G204: error }\n",
			files: map[string]string{"a.go": "package m\n\nimport \"os/exec\"\n\nfunc a(arg string) error {\n\tcmd := exec.Command(\"sh\",\n\t\t\"-c\", // #nosec G204 -- fixed set\n\t\targ)\n\treturn cmd.Run()\n}\n"},
		},
		{
			name:  "finding about the file",
			yaml:  "rules: { gosec/G116: error }\n",
			files: map[string]string{"a.go": "package m\n\nvar a = \"a\u202eb\" // #nosec G116 -- test data\n\nvar b = 1\n"},
		},
		{
			// gosec takes no notice of the second.
			name:  "two directives for gosec",
			yaml:  "rules: { gosec/G304: error, golyze/unused-suppression: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a(p string) (*os.File, error) {\n\t// #nosec G304 -- checked\n\t// #nosec G401 -- not for security\n\treturn os.Open(p)\n}\n"},
		},
		{
			// The old comment has no effect, so the new one is in use.
			name:  "comment that stays",
			yaml:  "rules: { gosec/G304: error, golyze/unused-suppression: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a(p string) (*os.File, error) {\n\t/* #nosec G304 --\n\t   checked */\n\treturn os.Open(p)\n}\n"},
		},
		{
			name:  "comment that also says something else",
			yaml:  "rules: { exhaustruct/missing-struct-fields: error, golyze/unused-suppression: error }\n",
			files: map[string]string{"a.go": "package m\n\ntype T struct{ A, B int }\n\n//exhaustruct:ignore,optional\nvar x = T{A: 1}\n"},
		},
		{
			name:  "comments that would come to life",
			yaml:  "rules: { errcheck/unchecked-error: error, gosec/G104: error, gosec/G302: error, gosec/G304: error, gocyclo/high-complexity: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:gosec // known\n//nolint:errcheck // without effect\nfunc a(p string) {\n\tos.Remove(p)\n\tos.Remove(p) //nolint:errcheck // rewritten\n}\n\nfunc b(p string) {\n\t// #nosec G304\n\tif err := os.Chmod(p, 0o777); err != nil {\n\t\tprintln()\n\t} // #nosec\n}\n"},
		},
		{
			name:   "region that stays open",
			yaml:   "rules: { revive/comment-spacings: error }\n",
			files:  map[string]string{"a.go": "package m\n\n//revive:disable:comment-spacings\n\n//Stands alone.\n\n//revive:enable:comment-spacings\n\nvar a int\n"},
			differ: []string{"back a.go:5 revive/comment-spacings"},
		},
		{
			name:  "region that ends behind code",
			yaml:  "rules: { revive/unused-parameter: error }\n",
			files: map[string]string{"a.go": "package m\n\nfunc a(\n\tp int, //revive:disable\n) {\n}\n\nfunc b(p, q int) { //revive:enable\n}\n\nfunc c(p int) {}\n"},
		},
		{
			name:  "revive at the end of the code",
			yaml:  "rules: { revive/unhandled-error: error, revive/function-length: { level: error, options: { arguments: [1, 0] } }, revive/unused-parameter: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a() {\n\tos.Remove(\n\t\t\"a\",\n\t) //revive:disable-line:unhandled-error\n}\n\nfunc b(p int) int {\n\tp++\n\t//revive:disable:function-length\n\tp++\n\treturn p\n}\n\n//revive:enable:function-length\n\n//revive:disable-next-line:unused-parameter\n// Of the next line.\nfunc c(p int) {}\n"},
		},
		{
			name:  "revive at the end of a doc comment",
			yaml:  "rules: { revive/exported: error }\n",
			files: map[string]string{"a.go": "// Package m is m.\npackage m\n\n// Wrong.\n//revive:disable:exported\nfunc A() {}\n\nfunc B() {}\n\n//revive:enable-line:exported\nfunc C() {}\n\n//revive:enable:exported\n"},
		},
		{
			name:  "makezero inside a statement",
			yaml:  "rules: { makezero/non-zero-length-append: { level: error, options: { always: true } } }\n",
			files: map[string]string{"a.go": "package m\n\nfunc f() []int { return nil }\n\nfunc a() {\n\tx, y :=\n\t\tmake([]int, 3), //nozero\n\t\tf()\n\t_, _ = x, y\n}\n"},
		},
		{
			name:  "region over doc comments",
			yaml:  "rules: { revive/exported: error }\n",
			files: map[string]string{"a.go": "// Package m is m.\npackage m\n\n//revive:disable:exported // C names\n\n// Mirrors a name.\nfunc A() {}\n\ntype (\n\t// Mirrors another.\n\tT int\n)\n\n//revive:enable:exported\n\n// B is seen.\nfunc B() {}\n"},
		},
		{
			name: "region over a doc comment with a finding",
			yaml: "rules: { godot/comment-period: error, revive/exported: error }\n",
			files: map[string]string{
				"a.go": "// Package m is m.\npackage m\n\n//revive:disable:exported\n\n// Mirrors a name\nfunc A() {}\n\n//revive:enable:exported\n",
				"b.go": "package m\n\n//revive:disable:exported\n\n/* Mirrors a name */\nfunc B() {}\n\n//revive:enable:exported\n",
			},
			differ: []string{"back a.go:6 revive/exported", "back b.go:5 revive/exported"},
		},
		{
			name: "file comment at a package doc with a finding",
			yaml: "rules: { godot/comment-period: { level: error, options: { scope: toplevel } }, errcheck/unchecked-error: error, revive/exported: error }\n",
			files: map[string]string{
				"a.go": "// Package m is m\npackage m\n\n//revive:disable:exported\n\nfunc A() {}\n",
				"b.go": "//nolint:errcheck\n// Package m is m\npackage  m\n\n//revive:disable:exported\n\nimport \"os\"\n\nfunc B() { os.Remove(\"a\") }\n",
			},
		},
		{
			name:   "region from a comment with a place of its own",
			yaml:   "rules: { godot/comment-period: error, revive/exported: error }\n",
			files:  map[string]string{"a.go": "// Package m is m.\npackage m\n\nvar x int\n\n// Mirrors a name.\n//\n//revive:disable:exported\nfunc A() {}\n\n// Mirrors another\nfunc B() {}\n\n//revive:enable:exported\n"},
			differ: []string{"back a.go:11 revive/exported"},
		},
		{
			name:  "region over the doc comment of an import",
			yaml:  "rules: { revive/comment-spacings: error }\n",
			files: map[string]string{"a.go": "package m\n\nimport (\n\t//revive:disable:comment-spacings\n\n\t//Hidden.\n\t_ \"os\"\n\n\t//revive:enable:comment-spacings\n\n\t_ \"io\" //Seen.\n)\n"},
		},
		{
			name:  "all among other names",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a() {\n\tos.Remove(\"a\") //nolint:gosec,all // why\n\tos.Remove(\"b\") //nolint:all,errcheck\n\tos.Remove(\"c\") //nolint:wsl_v5,all\n}\n"},
		},
		{
			name:  "comments behind another",
			yaml:  "rules: { errcheck/unchecked-error: error, godoclint/max-len: error }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck //godoclint:disable max-len\nfunc a() {\n\tos.Remove(\"a\")\n\tos.Remove(\"b\") //nolint:errcheck //gosec:disable G304\n\tos.Remove(\"c\") //nolint:errcheck //exhaustive:ignore\n\tos.Remove(\"d\") //nolint:errcheck // #nosec G304 -- why\n}\n"},
		},
		{
			name:  "block comment at the end",
			files: map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // cleaning up\nfunc a(p string) {\n\tos.Remove(p) /* #nosec G104 */\n\tos.Remove(p) /* #nosec G104 */ // text\n}\n"},
		},
		{
			name: "text that would be lost",
			yaml: "rules: { errcheck/unchecked-error: error, godoclint/max-len: error }\n",
			files: map[string]string{
				"a.go": "package m\n\n" + imports + "// b reads the long file. //godoclint:disable max-len\nfunc b() {}\n\n// Max-len: //godoclint:disable max-len\nfunc d() {}\n\n//godoclint:disable max-len\nfunc c() {}\n\nfunc a() {\n\tos.Remove(\"a\") //nolint:all legacy code\n}\n",
				"c.go": "package m\n\n// // the next is C, too:\n// //nolint:errcheck // for lint\nimport \"C\"\n",
			},
		},
		{
			name: "use that is not analyzed",
			yaml: "rules: { exhaustruct_v5/missing-struct-fields: error }\n",
			files: map[string]string{
				"dep/a.go": "package dep\n\n//exhaustruct:ignore\ntype T struct{ A, B int }\n",
				"a.go":     "package m\n\nimport \"example.com/m/dep\"\n\nvar x = dep.T{A: 1}\n",
				"use/a.go": "package use\n\nimport \"example.com/m/dep\"\n\nvar x = dep.T{A: 1}\n\nvar y int = \"\"\n",
			},
		},
		{
			name:  "last line",
			yaml:  "rules: { revive/exported: error }\n",
			files: map[string]string{"a.go": "package m\n\nfunc a() {}\n\n//revive:disable:exported generated names\n\nvar X = 1\n"},
		},
		{
			name:  "lint directive with two checks",
			yaml:  "rules: { unused/unused-object: error }\n",
			files: map[string]string{"a.go": "package m\n\n//lint:ignore SA4006,U1000 for later\nfunc a() {}\n"},
		},
		{
			// Only the first goes, with its line, and the finding of the second
			// stays that one's.
			name:   "equal comments",
			yaml:   "rules: { errcheck/unchecked-error: error, lll/long-line: { level: error, options: { line-length: 60 } } }\n",
			files:  map[string]string{"a.go": "package m\n\n" + imports + "//nolint:errcheck // a reason that makes the line longer than lll allows\nfunc a() {\n\tos.Remove(\"a\")\n}\n\nfunc b() {\n\t//nolint:errcheck // a reason that makes the line longer than lll allows\n\n\tprintln()\n}\n"},
			differ: []string{"hidden a.go:7 lll/long-line", "new a.go:9 lll/long-line"},
		},
		{
			name:  "gosec without a reason",
			yaml:  "rules: { gosec/G304: { level: error, options: { config: { global: { nosec-require-justification: true } } } } }\n",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a(p string) {\n\tprintln(p) // #nosec G304\n\tprintln(p) // #nosec G304 -- why\n\t_, _ = os.Open(p) // #nosec G304 -- why\n}\n"},
		},
		{
			name:  "comment between words",
			files: map[string]string{"a.go": "package m\n\n" + imports + "func a(p string) (*os.File, error) {\n   return/* #nosec G304 */os.Open(p)\n}\n"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			test.files["go.mod"] = "module example.com/m\n\ngo 1.27\n"
			for name, content := range test.files {
				p := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			yaml := cmp.Or(test.yaml, "rules: { errcheck/unchecked-error: error, gosec/G304: error }\n")
			c := rewritten(t, dir, yaml, test.differ...)
			golden(t, "rewrite/"+strings.ReplaceAll(test.name, " ", "-")+".txt", planned(t, dir, c))
		})
	}
}

// twoFiles is a module where a comment in each file hides a finding.
func twoFiles(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"a.go":   "package m\n\nimport \"os\"\n\nfunc a() { os.Remove(\"a\") } //nolint:errcheck\n",
		"b.go":   "package m\n\nimport \"os\"\n\nfunc b() { os.Remove(\"b\") } //nolint:errcheck\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const errcheckOnly = "rules: { errcheck/unchecked-error: error }\n"

// A finding that only the second run has is not taken for a hidden one when the
// code was edited in between.
func TestRewriteEditedCode(t *testing.T) {
	dir := twoFiles(t)
	lint := linter(t, dir)
	_, err := plan(t, errcheckOnly, func(l migrate.Lint) (*engine.Result, error) {
		if !l.HonorForeign {
			if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package m\n\nimport \"os\"\n\nfunc a() { os.Remove(\"a\") }\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return lint(l)
	})
	if err == nil || !strings.Contains(err.Error(), "a.go changed") {
		t.Errorf("got %v", err)
	}
}

// A rename would replace the link.
func TestRewriteSymbolicLink(t *testing.T) {
	dir, other := twoFiles(t), filepath.Join(t.TempDir(), "a.go")
	if err := os.Rename(filepath.Join(dir, "a.go"), other); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "a.go")); err != nil {
		t.Fatal(err)
	}
	c, err := plan(t, errcheckOnly, linter(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files) != 1 || len(c.Left) != 1 || c.Left[0].Why != "the file is a symbolic link" {
		t.Errorf("%d files, left %v", len(c.Files), c.Left)
	}
}

// Nor is one that no comment can hide, which the first run missed for another
// reason.
func TestRewriteFindingWithoutComment(t *testing.T) {
	dir := twoFiles(t)
	if err := os.WriteFile(filepath.Join(dir, "c.go"), []byte("package m\n\nimport \"os\"\n\nfunc c() { os.Remove(\"c\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lint, first := linter(t, dir), true
	c, err := plan(t, errcheckOnly, func(l migrate.Lint) (*engine.Result, error) {
		r, err := lint(l)
		if err == nil && first {
			first = false
			r.All = nil
		}
		return r, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Files) != 2 || len(c.Back) != 1 || filepath.Base(c.Back[0].Pos.Filename) != "c.go" {
		t.Errorf("%d files, back %v", len(c.Files), c.Back)
	}
}

// Nor does a comment of its linter elsewhere account for one.
func TestRewriteFindingWithCommentElsewhere(t *testing.T) {
	dir := twoFiles(t)
	if err := os.WriteFile(filepath.Join(dir, "c.go"), []byte("package m\n\nfunc c() {} // #nosec -- why\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lint, first := linter(t, dir), true
	c, err := plan(t, "rules: { gosec/G104: error }\n", func(l migrate.Lint) (*engine.Result, error) {
		r, err := lint(l)
		if err == nil && first {
			first = false
			r.All = nil
		}
		return r, err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Back) != 2 {
		t.Errorf("back %v", c.Back)
	}
	for path, src := range c.Files {
		if bytes.Contains(src, []byte("gosec/G104")) {
			t.Errorf("%s:\n%s", path, src)
		}
	}
}

// An edit saved while the files are replaced is kept, and the files replaced
// before are put back.
func TestCommitEditedFile(t *testing.T) {
	dir := twoFiles(t)
	a, b := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")
	before, err := os.ReadFile(a)
	if err != nil {
		t.Fatal(err)
	}
	staged, err := rewritten(t, dir, errcheckOnly).Stage()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("package m\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	left, err := staged.Commit()
	if err == nil || len(left) > 0 {
		t.Errorf("Commit: %v, %v", left, err)
	}
	gotA, _ := os.ReadFile(a)
	gotB, _ := os.ReadFile(b)
	files, _ := os.ReadDir(dir)
	if !bytes.Equal(gotA, before) || string(gotB) != "package m\n" || len(files) != 3 {
		t.Errorf("a.go:\n%s\nb.go:\n%s\n%d files", gotA, gotB, len(files))
	}
}
