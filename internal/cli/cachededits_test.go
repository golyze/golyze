package cli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/golyze/golyze/internal/cachetest"
)

// TestCachedEdits makes edits to the module of package cachetest and compares
// a run on the cache from before with one on an empty cache, after each edit
// and again after it is taken back. Each case has its rules alone, and with
// many others that can hide that they are stale.
//
// `go run ./internal/cachetest/generate` looks for cases that are missing
// here. A case that needs a rule written in Go belongs in internal/worker or
// with the other tests of this package, because it builds golyze.
func TestCachedEdits(t *testing.T) {
	const (
		unchecked  = "errcheck/unchecked-error: error"
		deprecated = "staticcheck/SA1019: error"
	)
	module := cachetest.Module()
	replaced := func(name, old, new string) cachetest.Files {
		if !strings.Contains(module[name], old) {
			t.Fatalf("%s does not have %q", name, old)
		}
		return cachetest.Files{name: strings.Replace(module[name], old, new, 1)}
	}
	appended := func(name, text string) cachetest.Files {
		return cachetest.Files{name: module[name] + "\n" + text + "\n"}
	}
	const workspace = "go 1.27\n\nuse ./m\n\nreplace example.com/lib => ./lib2\n"

	for _, tc := range []struct {
		name  string
		rules []string
		// files are there from the start, beside those of the module.
		files cachetest.Files
		args  string // default: ./...
		// earlier is made and taken back before edit.
		earlier, edit cachetest.Edit
		// same: the edit is one that changes nothing for a fresh run.
		same bool
		// stale and staleUndone name the open issue when the run after the
		// edit, or after it is taken back, is known to be wrong. The fix of
		// the issue removes them.
		stale, staleUndone string
	}{
		// What decides which packages and files a run covers.
		{name: "file added", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/a/added.go": "package a\n\nimport \"os\"\n\nfunc Added() { os.Remove(\"x\") }\n"}}},
		{name: "file deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"m/remove/r.go"}}},
		{name: "package added", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/added/added.go": "package added\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"}}},
		{name: "file added to a package in testdata that is imported", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/t/added.go": cachetest.Closer("t")}}},
		{name: "file added to a package in a directory with _ that is imported", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/_x/added.go": cachetest.Closer("x")}}},
		{name: "package added in testdata", rules: []string{unchecked}, args: "./testdata/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/added/added.go": "package added\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"}}, stale: "#128"},
		{name: "file added to a replaced module", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"lib/added.go": cachetest.Closer("lib")}}, stale: "#149"},
		{name: "only file of a replaced module deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"lib/lib.go"}}, staleUndone: "#149"},
		{name: "only file of an imported package in a directory with _ deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"m/_x/x.go"}}, staleUndone: "#149"},
		{name: "replacement changed", rules: []string{unchecked}, edit: cachetest.Edit{Write: replaced("m/go.mod", "../lib", "../lib2")}},
		{name: "go.work created in a parent directory", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": workspace}}, stale: "#149"},
		{name: "go.work edited in a parent directory", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": strings.Replace(workspace, "./lib2", "./lib", 1)}}, stale: "#149"},
		{name: "go.work deleted in a parent directory", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Remove: []string{"go.work"}}, stale: "#149"},
		{name: "only file of a package left out of the build", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/remove/r.go": "//go:build never\n\n" + module["m/remove/r.go"]}}, staleUndone: "#261"},
		{name: "embedded file edited", rules: []string{unchecked}, edit: cachetest.Edit{Write: appended("m/embed/data.txt", "more")}, same: true},
		// golyze skips app.ts, but without it the arguments are wrong.
		{name: "skipped argument deleted", rules: []string{unchecked}, files: cachetest.Files{"m/_web/app.ts": ""}, args: "remove/r.go ./_web/app.ts", edit: cachetest.Edit{Remove: []string{"m/_web/app.ts"}}},

		// What a package depends on in others.
		{name: "comment added", rules: []string{unchecked}, edit: cachetest.Edit{Write: appended("m/a/a.go", "// The end.")}, same: true},
		// c refers to b.S only, and the rule looks b.I up by name.
		{name: "method added to an interface that a rule names", rules: []string{"local/impl: error"}, edit: cachetest.Edit{Write: replaced("m/b/b.go", "interface{ M() }", "interface{ M(); Q() }")}},
		// The rule does not run on a package with a broken import. Among many
		// rules, others make golyze check d again anyway.
		{name: "blank import broken", rules: []string{"ineffassign/ineffectual-assignment: error"}, edit: cachetest.Edit{Write: appended("m/a/a.go", "func Broken(")}},
		// c does not import a, whose method it calls.
		{name: "method of an indirect import deprecated", rules: []string{deprecated}, edit: cachetest.Edit{Write: replaced("m/a/a.go", "func (X) Old()", "// Old is old.\n//\n// Deprecated: use another.\nfunc (X) Old()")}},
		// b has a test, and c calls a method of a type of a.
		{name: "indirect import deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"m/a/a.go"}}, staleUndone: "#262"},
		// Without that call, c is stale only after the next edit.
		{name: "indirect import deleted, restored and broken", rules: []string{"local/impl: error"}, files: replaced("m/c/c.go", "func G() { b.New().F.Old() }\n", ""), earlier: cachetest.Edit{Remove: []string{"m/a/a.go"}}, edit: cachetest.Edit{Write: appended("m/a/a.go", "func Broken(")}, stale: "#262"},
		{name: "field of an import made optional", rules: []string{"exhaustruct_v5/missing-struct-fields: error"}, edit: cachetest.Edit{Write: replaced("m/a/a.go", "S string", "S string //exhaustruct:optional")}, stale: "#150"},

		// What only one rule reads.
		{name: "pattern rule edited", rules: []string{"local/impl: error"}, edit: cachetest.Edit{Write: replaced("m/.golyze/rules/impl.yaml", "is an I", "is one")}},
		{name: ".git created in a package", rules: []string{"revive/package-directory-mismatch: error"}, edit: cachetest.Edit{Write: cachetest.Files{"m/dir/.git/": ""}}, stale: "#149"},
		{name: "header template edited", rules: []string{"goheader/header-mismatch: { level: error, options: { template-path: header.txt } }"}, files: cachetest.Files{"m/header/h.go": "// Copyright of m\n\npackage header\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/header.txt": "Copyright of n\n"}}, stale: "#150"},
		{name: ".godoclint.yaml created", rules: []string{"godoclint/start-with-name: error"}, files: cachetest.Files{"m/doc/d.go": "package doc\n\n// Does something.\nfunc F() {}\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/.godoclint.yaml": "default: none\n"}}, stale: "#150"},
	} {
		for _, config := range []struct{ name, text string }{
			{"alone", cachetest.Config(tc.rules...)},
			{"with many", cachetest.ManyConfig(tc.rules...)},
		} {
			t.Run(tc.name+"/"+config.name, func(t *testing.T) {
				t.Parallel()
				dir, cache := t.TempDir(), t.TempDir()
				write := func(files cachetest.Files) {
					t.Helper()
					if err := files.Write(dir); err != nil {
						t.Fatal(err)
					}
				}
				write(module)
				write(tc.files)
				write(cachetest.Files{"m/golyze.yaml": config.text})
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				args := strings.Fields(tc.args)
				if len(args) == 0 {
					args = []string{"./..."}
				}
				run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, cachetest.Main), Env: []string{keptEnv + "=2"}, Args: args, Limit: time.Minute}.Run
				// The first run is one on an empty cache, for the files as they
				// are again after each undo.
				base, _ := run(cache)

				check := func(step, stale string, runs cachetest.Runs) {
					t.Helper()
					diff := runs.Diff()
					switch {
					case !runs.Ended():
						t.Errorf("%s:\n%s", step, diff)
					case stale != "" && diff == "":
						t.Errorf("%s: the cache no longer changes what golyze reports: remove the mark of %s from this case", step, stale)
					case stale == "" && diff != "":
						t.Errorf("%s: the cache changes what golyze reports\n%s", step, diff)
					}
				}
				change := func(e cachetest.Edit) (undo func()) {
					t.Helper()
					back, err := e.Apply(dir)
					if err != nil {
						t.Fatal(err)
					}
					return func() {
						t.Helper()
						if err := back(); err != nil {
							t.Fatal(err)
						}
					}
				}
				if len(tc.earlier.Write)+len(tc.earlier.Remove) > 0 {
					undo := change(tc.earlier)
					check("after the earlier edit", "", cachetest.Compare(cache, t.TempDir(), run))
					undo()
					back, _ := run(cache)
					check("after undoing the earlier edit", "", cachetest.Runs{Cached: back, Fresh: base})
				}
				undo := change(tc.edit)
				edited := cachetest.Compare(cache, t.TempDir(), run)
				check("after the edit", tc.stale, edited)
				if same := slices.Equal(edited.Fresh, base); same != tc.same {
					t.Errorf("the edit leaves what a run on an empty cache reports as it was: %v, want %v\n%s", same, tc.same, strings.Join(base, "\n"))
				}
				undo()
				back, _ := run(cache)
				check("after undoing the edit", tc.staleUndone, cachetest.Runs{Cached: back, Fresh: base})
			})
		}
	}
}
