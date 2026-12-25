package cli

import (
	"cmp"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	// Two modules can have the package example.com/lib/v.
	otherModule := replaced("m/go.mod", "replace", "require example.com/lib/v v0.0.0\n\nreplace example.com/lib/v => ../v\n\nreplace")
	otherModule["v/go.mod"], otherModule["v/v.go"] = "module example.com/lib/v\n\ngo 1.27\n", "package v\n"
	otherModule["m/a/uses.go"] = "package a\n\nimport _ \"example.com/lib/v\"\n"
	// In a workspace, a module decides versions also when nothing imports it.
	selected := replaced("m/go.mod", "replace", "require (\n\texample.com/tool v1.0.0\n\texample.com/v v1.0.0\n)\n\nreplace")
	maps.Copy(selected, cachetest.Files{
		"go.work":     "go 1.27\n\nuse ./m\n\nreplace example.com/tool => ./tool\n\nreplace example.com/v v1.0.0 => ./v1\n\nreplace example.com/v v1.5.0 => ./v5\n",
		"tool/go.mod": "module example.com/tool\n\ngo 1.27\n",
		"v1/go.mod":   "module example.com/v\n\ngo 1.27\n",
		"v1/v.go":     "package v\n\nfunc F() {}\n",
		"v5/go.mod":   "module example.com/v\n\ngo 1.27\n",
		"v5/v.go":     "package v\n\nfunc F() error { return nil }\n",
		"m/a/uses.go": "package a\n\nimport \"example.com/v\"\n\nfunc Uses() { v.F() }\n",
	})

	const added = "package added\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"
	const badNameTest = "package bad_name_test\n"
	// far does not import b, whose I the rule names.
	const farSource = "package far\n\nfunc use(any) {}\n\ntype S struct{}\n\nfunc (S) M() int { return 0 }\n\nfunc F() { use(S{}) }\n"
	far := replaced("m/b/b.go", "interface{ M() }", "interface{ M() a.R }")
	far["m/far/far.go"], far["m/a/r.go"] = farSource, "package a\n\ntype R = int\n"
	blank := maps.Clone(far)
	blank["m/far/far.go"] = strings.Replace(farSource, "far\n", "far\n\nimport _ \"example.com/m/b\"\n", 1)
	short := maps.Clone(far)
	short["m/.golyze/rules/short.yaml"] = strings.Replace(module["m/.golyze/rules/impl.yaml"], "example.com/m/b.I", "b.I", 1)
	farI := func(new string) cachetest.Files {
		return cachetest.Files{"m/b/b.go": strings.Replace(far["m/b/b.go"], "type I interface{ M() a.R }", new, 1)}
	}
	// The type that the rule names changes with the header of its package.
	cgo := cachetest.Files{
		"m/far/far.go":              strings.Replace(farSource, "M() int { return 0 }", "M() (a [1]int) { return a }", 1),
		"m/h/h.go":                  "package h\n\n// #include \"n.h\"\nimport \"C\"\n\ntype I interface{ M() [C.N]int }\n",
		"m/h/n.h":                   "#define N 2\n",
		"m/.golyze/rules/impl.yaml": strings.Replace(module["m/.golyze/rules/impl.yaml"], "example.com/m/b.I", "example.com/m/h.I", 1),
	}
	never := func(name string) cachetest.Files { return cachetest.Files{name: "//go:build never\n\n" + added} }
	// go walks no module in testdata, unless a pattern starts there.
	inside := replaced("m/go.mod", "../lib", "./testdata/lib")
	inside["m/testdata/lib/go.mod"], inside["m/testdata/lib/lib.go"] = module["lib/go.mod"], module["lib/lib.go"]
	inside["m/testdata/lib/b/"] = ""
	insideTagged := maps.Clone(inside)
	maps.Copy(insideTagged, never("m/testdata/lib/tag/tag.go"))
	ruleModule := cachetest.Files{"m/.golyze/rules/go.mod": "module example.com/m/rules\n\ngo 1.27\n", "m/.golyze/rules/r.go": "package rules\n", "m/.golyze/rules/added/": ""}

	// ruleguard type-checks its rules, for which their module needs a dsl.
	ruleguard := replaced("m/go.mod", "replace", "require github.com/quasilyte/go-ruleguard/dsl v0.0.0\n\nreplace github.com/quasilyte/go-ruleguard/dsl => ../dsl\n\nreplace")
	ruleguard["dsl/go.mod"] = "module github.com/quasilyte/go-ruleguard/dsl\n\ngo 1.27\n"
	ruleguard["dsl/dsl.go"] = "package dsl\n\ntype Matcher map[string]any\n\nfunc (m Matcher) Match(string, ...string) Matcher { return m }\n\nfunc (m Matcher) Report(string) Matcher { return m }\n"
	ruleguard["m/self/s.go"] = "package self\n\nfunc F(x int) bool { return x == x }\n\nfunc G(x int) bool { return x != x }\n"
	guard := func(name, group, pattern string) cachetest.Files {
		return cachetest.Files{name: "//go:build ruleguard\n\npackage gorules\n\nimport \"github.com/quasilyte/go-ruleguard/dsl\"\n\nfunc " + group + "(m dsl.Matcher) { m.Match(`" + pattern + "`).Report(`self comparison`) }\n"}
	}
	guarded := func(name string) cachetest.Files {
		out := maps.Clone(ruleguard)
		maps.Copy(out, guard(name, "same", "$x == $x"))
		out["m/_rules/b/"] = ""
		return out
	}
	missing := maps.Clone(ruleguard)
	missing["m/_tools/"] = ""
	guardedBy := func(rules string) []string {
		return []string{"gocritic/ruleguard: { level: error, options: { rules: \"" + rules + "\" } }"}
	}

	for _, tc := range []struct {
		name  string
		rules []string
		// files are there from the start, beside those of the module.
		files cachetest.Files
		args  string // default: ./...
		dir   string // of the run, default: cachetest.Main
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
		{name: "package added in testdata", rules: []string{unchecked}, args: "./testdata/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/added/added.go": "package added\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"}}},
		{name: "package added in testdata beside the only one", rules: []string{unchecked}, files: cachetest.Files{"m/testdata/s/a/a.go": added, "m/testdata/s/b/": ""}, args: "./testdata/s/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/s/b/b.go": added}}},
		{name: "only file back in a package in testdata", rules: []string{unchecked}, files: never("m/testdata/tag/tag.go"), args: "./testdata/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/tag/tag.go": added}}},
		{name: "package added in a module that is replaced by one in testdata", rules: []string{unchecked}, files: inside, args: "example.com/lib/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/lib/b/b.go": added}}},
		{name: "only file back in a module that is replaced by one in testdata", rules: []string{unchecked}, files: insideTagged, args: "example.com/lib/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/lib/tag/tag.go": added}}},
		{name: "package added in the module of the rules", rules: []string{unchecked}, files: ruleModule, dir: "m/.golyze/rules", edit: cachetest.Edit{Write: cachetest.Files{"m/.golyze/rules/added/added.go": added}}},
		{name: "file added to a replaced module", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"lib/added.go": cachetest.Closer("lib")}}},
		{name: "only file of a replaced module deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"lib/lib.go"}}},
		{name: "only file of an imported package in a directory with _ deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"m/_x/x.go"}}},
		{name: "replacement changed", rules: []string{unchecked}, edit: cachetest.Edit{Write: replaced("m/go.mod", "../lib", "../lib2")}},
		{name: "go.work created in a parent directory", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": workspace}}},
		{name: "go.work edited in a parent directory", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Write: cachetest.Files{"go.work": strings.Replace(workspace, "./lib2", "./lib", 1)}}},
		{name: "go.work deleted in a parent directory", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Remove: []string{"go.work"}}},
		{name: "only file of a package left out of the build", rules: []string{unchecked}, edit: cachetest.Edit{Write: cachetest.Files{"m/remove/r.go": "//go:build never\n\n" + module["m/remove/r.go"]}}},
		{name: "malformed build constraint corrected", rules: []string{unchecked}, files: cachetest.Files{"m/a/added.go": "//go:build linux ||\n\n" + added}, edit: cachetest.Edit{Write: cachetest.Files{"m/a/added.go": strings.Replace(added, "package added", "package a", 1)}}},
		{name: "package added that an import of a replaced module misses", rules: []string{unchecked}, files: cachetest.Files{"m/a/uses.go": "package a\n\nimport \"example.com/lib/x/y\"\n\nfunc Uses() { y.F() }\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib/x/y/y.go": "package y\n\nfunc F() error { return nil }\n"}}},
		{name: "package added at an import path of another module", rules: []string{unchecked}, files: otherModule, edit: cachetest.Edit{Write: cachetest.Files{"lib/v/v.go": "package v\n"}}},
		{name: "go.mod added above an imported package", rules: []string{unchecked}, files: cachetest.Files{"m/a/uses.go": "package a\n\nimport _ \"example.com/lib/x/y\"\n", "lib/x/y/y.go": "package y\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib/x/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above the directory of the rules", rules: []string{unchecked}, files: cachetest.Files{"m/.golyze/rules/x/x.go": added}, args: "./.golyze/rules/...", edit: cachetest.Edit{Write: cachetest.Files{"m/.golyze/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above where a pattern starts in testdata", rules: []string{unchecked}, files: cachetest.Files{"m/testdata/s/a/a.go": added}, args: "./testdata/s/a/...", edit: cachetest.Edit{Write: cachetest.Files{"m/testdata/s/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod added above where a pattern starts in a replaced module", rules: []string{unchecked}, files: cachetest.Files{"lib/x/y/y.go": added}, args: "../lib/x/y/...", edit: cachetest.Edit{Write: cachetest.Files{"lib/x/go.mod": "module example.com/x\n\ngo 1.27\n"}}},
		{name: "go.mod edited of a replaced module without a package in the run", rules: []string{unchecked}, files: selected, edit: cachetest.Edit{Write: cachetest.Files{"tool/go.mod": selected["tool/go.mod"] + "\nrequire example.com/v v1.5.0\n"}}},
		{name: "go.mod broken of a workspace module without a package in the run", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace + "\nuse ./lib3\n", "lib3/go.mod": "module example.com/lib3\n\ngo 1.27\n"}, edit: cachetest.Edit{Write: cachetest.Files{"lib3/go.mod": "nonsense\n"}}},
		{name: "vendor directory added to a workspace", rules: []string{unchecked}, files: cachetest.Files{"go.work": workspace}, edit: cachetest.Edit{Write: cachetest.Files{"vendor/modules.txt": "## workspace\n"}}},
		{name: "only file back in a package named by its import path", rules: []string{unchecked}, files: cachetest.Files{"m/remove/r.go": "//go:build never\n\n" + module["m/remove/r.go"]}, args: "example.com/m/...", edit: cachetest.Edit{Write: cachetest.Files{"m/remove/r.go": module["m/remove/r.go"]}}},
		{name: "embedded file edited", rules: []string{unchecked}, edit: cachetest.Edit{Write: appended("m/embed/data.txt", "more")}, same: true},
		// golyze skips app.ts, but without it the arguments are wrong.
		{name: "skipped argument deleted", rules: []string{unchecked}, files: cachetest.Files{"m/_web/app.ts": ""}, args: "remove/r.go ./_web/app.ts", edit: cachetest.Edit{Remove: []string{"m/_web/app.ts"}}},

		// What a package depends on in others.
		{name: "comment added", rules: []string{unchecked}, edit: cachetest.Edit{Write: appended("m/a/a.go", "// The end.")}, same: true},
		// c refers to b.S only, and the rule looks b.I up by name.
		{name: "method added to an interface that a rule names", rules: []string{"local/impl: error"}, edit: cachetest.Edit{Write: replaced("m/b/b.go", "interface{ M() }", "interface{ M(); Q() }")}},
		{name: "method added to an interface of a package that is not imported", rules: []string{"local/impl: error"}, files: far, edit: cachetest.Edit{Write: farI("type I interface{ M() a.R; Q() }")}},
		{name: "method added to an interface of a package that is imported for its side effects", rules: []string{"local/impl: error"}, files: blank, edit: cachetest.Edit{Write: farI("type I interface{ M() a.R; Q() }")}},
		{name: "function body edited beside an interface of a package that is not imported", rules: []string{"local/impl: error"}, files: far, edit: cachetest.Edit{Write: cachetest.Files{"m/b/b.go": strings.Replace(far["m/b/b.go"], "a.X{N: 1}", "a.X{N: 2}", 1)}}, same: true},
		{name: "type changed that an interface of a package that is not imported refers to", rules: []string{"local/impl: error"}, files: far, edit: cachetest.Edit{Write: cachetest.Files{"m/a/r.go": "package a\n\ntype R = string\n"}}},
		{name: "interface deleted from a package that is not imported", rules: []string{"local/impl: error"}, files: far, edit: cachetest.Edit{Write: farI("")}},
		{name: "interface broken in a package that is not imported", rules: []string{"local/impl: error"}, files: far, edit: cachetest.Edit{Write: farI("type I interface{ M() a.Q }")}},
		{name: "C header edited of a package that is not imported", rules: []string{"local/impl: error"}, files: cgo, edit: cachetest.Edit{Write: cachetest.Files{"m/h/n.h": "#define N 1\n"}}},
		{name: "package added with the name of one that a rule names", rules: []string{"local/short: error"}, files: short, edit: cachetest.Edit{Write: cachetest.Files{"m/z/b/b.go": "package b\n\ntype I interface{ Z() }\n"}}},
		{name: "Is method added to another type of an imported package", rules: []string{"golyze/new-pointer-comparison: error"}, files: cachetest.Files{"m/op/op.go": "package op\n\ntype Op struct{ N int }\n\nfunc (*Op) Error() string { return \"\" }\n\ntype other struct{}\n", "m/use/use.go": "package use\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/op\"\n)\n\nfunc F(err error) bool { return errors.Is(err, &op.Op{}) }\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/op/op.go": "package op\n\ntype Op struct{ N int }\n\nfunc (*Op) Error() string { return \"\" }\n\ntype other struct{}\n\nfunc (other) Is(error) bool { return true }\n"}}},
		{name: "Is method added to the package of an aliased type", rules: []string{"golyze/new-pointer-comparison: error"}, files: cachetest.Files{"m/op/op.go": "package op\n\ntype Op struct{ N int }\n\nfunc (*Op) Error() string { return \"\" }\n\ntype other struct{}\n\nvar _ = other{}\n", "m/mid/mid.go": "package mid\n\nimport \"example.com/m/op\"\n\ntype Op = op.Op\n", "m/use/use.go": "package use\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/mid\"\n)\n\nfunc F(err error) bool { return errors.Is(err, &mid.Op{}) }\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/op/op.go": "package op\n\ntype Op struct{ N int }\n\nfunc (*Op) Error() string { return \"\" }\n\ntype other struct{}\n\nvar _ = other{}\n\nfunc (other) Is(error) bool { return true }\n"}}, same: true},
		// The rule does not run on a package with a broken import. Among many
		// rules, others make golyze check d again anyway.
		{name: "blank import broken", rules: []string{"ineffassign/ineffectual-assignment: error"}, edit: cachetest.Edit{Write: appended("m/a/a.go", "func Broken(")}},
		// c does not import a, whose method it calls.
		{name: "method of an indirect import deprecated", rules: []string{deprecated}, edit: cachetest.Edit{Write: replaced("m/a/a.go", "func (X) Old()", "// Old is old.\n//\n// Deprecated: use another.\nfunc (X) Old()")}},
		// b has a test, and c calls a method of a type of a.
		{name: "indirect import deleted", rules: []string{unchecked}, edit: cachetest.Edit{Remove: []string{"m/a/a.go"}}},
		// Without that call, a stale c would show only after the next edit.
		{name: "indirect import deleted, restored and broken", rules: []string{"local/impl: error"}, files: replaced("m/c/c.go", "func G() { b.New().F.Old() }\n", ""), earlier: cachetest.Edit{Remove: []string{"m/a/a.go"}}, edit: cachetest.Edit{Write: appended("m/a/a.go", "func Broken(")}},
		{name: "field of an import made optional", rules: []string{"exhaustruct_v5/missing-struct-fields: error"}, edit: cachetest.Edit{Write: replaced("m/a/a.go", "S string", "S string //exhaustruct:optional")}},

		// What only one rule reads.
		{name: "pattern rule edited", rules: []string{"local/impl: error"}, edit: cachetest.Edit{Write: replaced("m/.golyze/rules/impl.yaml", "is an I", "is one")}},
		{name: "error returned by a method of an import, for revive's own type check", rules: []string{"revive/unhandled-error: error"}, edit: cachetest.Edit{Write: cachetest.Files{"lib/added.go": cachetest.Closer("lib")}}},
		{name: ".git created in a package", rules: []string{"revive/package-directory-mismatch: error"}, edit: cachetest.Edit{Write: cachetest.Files{"m/dir/.git/": ""}}},
		{name: "directory go.mod created in a package", rules: []string{"revive/package-directory-mismatch: error"}, edit: cachetest.Edit{Write: cachetest.Files{"m/dir/go.mod/": ""}}},
		{name: "external test edited beside a package with a bad name", rules: []string{"revive/package-naming: error"}, files: cachetest.Files{"m/bad_name/b.go": "package bad_name\n", "m/bad_name/x_test.go": badNameTest}, edit: cachetest.Edit{Write: cachetest.Files{"m/bad_name/x_test.go": badNameTest + "\nvar _ = 1\n"}}, same: true},
		{name: "package with a bad name generated beside its external test", rules: []string{"revive/package-naming: error"}, files: cachetest.Files{"m/bad_name/b.go": "package bad_name\n", "m/bad_name/x_test.go": badNameTest}, edit: cachetest.Edit{Write: cachetest.Files{"m/bad_name/b.go": "// Code generated by x. DO NOT EDIT.\n\npackage bad_name\n"}}},
		{name: "header template edited", rules: []string{"goheader/header-mismatch: { level: error, options: { template-path: header.txt } }"}, files: cachetest.Files{"m/header/h.go": "// Copyright of m\n\npackage header\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/header.txt": "Copyright of n\n"}}},
		{name: ".godoclint.yaml created", rules: []string{"godoclint/start-with-name: error"}, files: cachetest.Files{"m/doc/d.go": "package doc\n\n// Does something.\nfunc F() {}\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/.godoclint.yaml": "default: none\n"}}},
		{name: ".godoclint.yaml edited", rules: []string{"godoclint/start-with-name: error"}, files: cachetest.Files{"m/doc/d.go": "package doc\n\n// Does something.\nfunc F() {}\n", "m/.godoclint.yaml": "default: basic\n"}, edit: cachetest.Edit{Write: cachetest.Files{"m/.godoclint.yaml": "default: none\n"}}},
		{name: "ruleguard rules edited", rules: guardedBy("_rules/r.go"), files: guarded("m/_rules/r.go"), edit: cachetest.Edit{Write: guard("m/_rules/r.go", "same", "$x != $x")}},
		{name: "ruleguard rules edited that a glob matches", rules: guardedBy("_rules/*.go"), files: guarded("m/_rules/r.go"), edit: cachetest.Edit{Write: guard("m/_rules/r.go", "same", "$x != $x")}},
		{name: "ruleguard rules added that a glob matches", rules: guardedBy("_rules/*.go"), files: guarded("m/_rules/r.go"), edit: cachetest.Edit{Write: guard("m/_rules/added.go", "other", "$x != $x")}},
		{name: "ruleguard rules added in a directory that a glob matches", rules: guardedBy("_rules/*/r.go"), files: guarded("m/_rules/a/r.go"), edit: cachetest.Edit{Write: guard("m/_rules/b/r.go", "other", "$x != $x")}},
		{name: "ruleguard rules added in a directory that is missing", rules: guardedBy("_tools/rules/*.go"), files: missing, edit: cachetest.Edit{Write: guard("m/_tools/rules/r.go", "same", "$x == $x")}},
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
				run := cachetest.Command{Exe: exe, Dir: filepath.Join(dir, cmp.Or(tc.dir, cachetest.Main)), Env: []string{keptEnv + "=2"}, Args: args, Limit: time.Minute}.Run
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

// TestCachedPermissions is TestCachedEdits for what may be read, which changes
// no modification time. A run that cannot read a part of the module fails, as
// go list does, and names it.
func TestCachedPermissions(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("permissions do not keep this user from reading")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	module := cachetest.Module()
	const added = "package added\n\nimport \"os\"\n\nfunc F() { os.Remove(\"x\") }\n"
	// c imports b, which the runs of one package depend on.
	user := cachetest.Files{"m/c/user.go": "package c\n\nimport \"os\"\n\nfunc R() { os.Remove(\"x\") }\n"}
	replaced := cachetest.Files{"lib/sub/s.go": "package sub\n", "m/c/user.go": "package c\n\nimport (\n\t\"os\"\n\n\t_ \"example.com/lib/sub\"\n)\n\nfunc R() { os.Remove(\"x\") }\n"}
	// Sorted before most packages of the module, which go list then leaves out.
	dir := cachetest.Files{"m/aaa/added.go": added}
	for _, tc := range []struct {
		name  string
		files cachetest.Files
		args  string // default: ./...
		path  string // loses its permissions
		mode  os.FileMode
		// read: go does not read path, so the run does not fail.
		read bool
		// dependency: path is in a package that the run only imports, so
		// it reports the import.
		dependency bool
	}{
		{name: "directory", files: dir, path: "m/aaa"},
		{name: "directory without search permission", files: dir, path: "m/aaa", mode: 0o444},
		{name: "directory without read permission", files: dir, path: "m/aaa", mode: 0o111},
		{name: "directory without Go files", files: cachetest.Files{"m/aaa/data.txt": ""}, path: "m/aaa"},
		{name: "directory with a module pattern", files: dir, args: "example.com/m/...", path: "m/aaa"},
		{name: "directory without search permission with a module pattern", files: dir, args: "example.com/m/...", path: "m/aaa", mode: 0o444},
		{name: "directory in testdata that the pattern starts in", files: cachetest.Files{"m/testdata/s/a/a.go": added, "m/testdata/s/b/b.go": added}, args: "./testdata/s/...", path: "m/testdata/s/b"},
		{name: "one file of a package", files: cachetest.Files{"m/aaa/a.go": "package added\n", "m/aaa/added.go": added}, path: "m/aaa/added.go"},
		{name: "directory with _", files: cachetest.Files{"m/_aaa/added.go": added}, path: "m/_aaa", read: true},
		{name: "directory with .", files: cachetest.Files{"m/.aaa/added.go": added}, path: "m/.aaa", read: true},
		{name: "testdata", files: cachetest.Files{"m/testdata/aaa/added.go": added}, path: "m/testdata", read: true},
		{name: "directory in a nested module", files: cachetest.Files{"m/aaa/go.mod": "module example.com/aaa\n\ngo 1.27\n", "m/aaa/b/added.go": added}, path: "m/aaa/b", read: true},
		{name: "directory of a dependency", files: user, args: "./c", path: "m/b", dependency: true},
		{name: "file of a dependency", files: user, args: "./c", path: "m/b/b.go", dependency: true},
		{name: "directory of a dependency in a replaced module", files: replaced, path: "lib/sub", dependency: true},
		{name: "file of a dependency in a replaced module", files: replaced, path: "lib/sub/s.go", dependency: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, cache := t.TempDir(), t.TempDir()
			for _, files := range []cachetest.Files{module, tc.files, {"m/golyze.yaml": cachetest.Config("errcheck/unchecked-error: error")}} {
				if err := files.Write(root); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(root, filepath.FromSlash(tc.path))
			fi, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			chmod := func(mode os.FileMode) {
				t.Helper()
				if err := os.Chmod(path, mode); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { _ = os.Chmod(path, fi.Mode()) })
			args := strings.Fields(cmp.Or(tc.args, "./..."))
			run := cachetest.Command{Exe: exe, Dir: filepath.Join(root, cachetest.Main), Env: []string{keptEnv + "=2"}, Args: args, Limit: time.Minute}.Run
			check := func(step string) []string {
				t.Helper()
				runs := cachetest.Compare(cache, t.TempDir(), run)
				if diff := runs.Diff(); !runs.Ended() || diff != "" {
					t.Errorf("%s: the cache changes what golyze reports\n%s", step, diff)
				}
				return runs.Fresh
			}
			unreadable := func(step string) {
				t.Helper()
				got := check(step)
				all := strings.Join(got, "\n")
				if tc.dependency {
					if !strings.Contains(all, "golyze/typecheck") || !strings.Contains(all, "permission denied") {
						t.Errorf("%s: the import is not reported:\n%s", step, all)
					}
					return
				}
				failed := strings.Contains(all, "permission denied") && strings.Contains(all, filepath.Base(path)) && !slices.Contains(got, "exit code 1")
				if failed == tc.read {
					t.Errorf("%s: the run failing for the permissions is %v, want %v:\n%s", step, failed, !tc.read, all)
				}
			}
			// The first run on the cache is one that cannot read, then one that can.
			chmod(tc.mode)
			unreadable("on an empty cache")
			chmod(fi.Mode())
			base := check("after the permissions came back")
			if !slices.Contains(base, "exit code 1") {
				t.Errorf("the readable module reports nothing:\n%s", strings.Join(base, "\n"))
			}
			chmod(tc.mode)
			unreadable("after a run that read everything")
			chmod(fi.Mode())
			check("after the permissions came back again")
		})
	}
}

// TestCachedEnvironment is TestCachedEdits for the variables that decide what a
// run finds, and for the go.mod that one of them names.
func TestCachedEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the compiler and pkg-config are shell scripts")
	}
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Fatal(err)
	}
	cc := strings.TrimSpace(string(out))
	if _, err := exec.LookPath(strings.Fields(cc)[0]); err != nil {
		t.Skip("no C compiler")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// T is a number unless the compiler is told that it is a pointer.
	cgo := func(directive string) cachetest.Files {
		return cachetest.Files{"m/importer/i.go": "package importer\n\nimport _ \"example.com/m/cgo\"\n", "m/cgo/c.go": "package cgo\n\n// " + directive + "\n// #ifdef POINTER\n// typedef int *T;\n// #else\n// typedef int T;\n// #endif\nimport \"C\"\n\nvar V C.T = 1\n"}
	}
	// far has an I or not, by the length of an array in cgo, which it does not import.
	far := cachetest.Files{
		"m/golyze.yaml":            cachetest.Config("local/far: error"),
		"m/.golyze/rules/far.yaml": "message: \"{x} is an I.\"\nhint: Pass something else.\npattern: use($x)\nwhere:\n  x: { implements: example.com/m/cgo.I }\n",
		"m/cgo/c.go":               "package cgo\n\n// #cgo pkg-config: some\n// #ifdef POINTER\n// #define N 1\n// #else\n// #define N 2\n// #endif\nimport \"C\"\n\ntype I interface{ M() [C.N]int }\n",
		"m/far/f.go":               "package far\n\nfunc use(any) {}\n\ntype S struct{}\n\nfunc (S) M() (a [1]int) { return a }\n\nfunc F() { use(S{}) }\n",
	}
	module := cachetest.Module()
	for _, tc := range []struct {
		name   string
		files  cachetest.Files
		edit   cachetest.Edit
		before string // DIR is the directory of the files
		after  string // default: before
		args   string // default: ./...
	}{
		{name: "CC", files: cgo("// See below."), before: "CC=" + cc, after: "CC=DIR/cc"},
		{name: "PKG_CONFIG", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG=DIR/no-flags", after: "PKG_CONFIG=DIR/pointer"},
		{name: "PKG_CONFIG_PATH", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number", after: "PKG_CONFIG_PATH=DIR/pointers"},
		{name: "file that pkg-config reads", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number",
			edit: cachetest.Edit{Write: cachetest.Files{"number/some": "-DPOINTER\n"}}},
		{name: "pkg-config fails for an import", files: cgo("#cgo pkg-config: some"), before: "PKG_CONFIG_PATH=DIR/number", after: "PKG_CONFIG_PATH=DIR/nowhere", args: "./importer"},
		{name: "PKG_CONFIG_PATH for a type that a rule names", files: far, before: "PKG_CONFIG_PATH=DIR/number", after: "PKG_CONFIG_PATH=DIR/pointers"},
		{name: "file that -modfile names", files: cachetest.Files{"other.mod": module["m/go.mod"]},
			edit:   cachetest.Edit{Write: cachetest.Files{"other.mod": strings.Replace(module["m/go.mod"], "../lib", "../lib2", 1)}},
			before: "GOFLAGS=-modfile=DIR/other.mod"},
		{name: "file that a quoted -modfile names", files: cachetest.Files{"other.mod": module["m/go.mod"]},
			edit:   cachetest.Edit{Write: cachetest.Files{"other.mod": strings.Replace(module["m/go.mod"], "../lib", "../lib2", 1)}},
			before: "GOFLAGS='-modfile=DIR/other.mod'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, cache := t.TempDir(), t.TempDir()
			for _, files := range []cachetest.Files{module, {
				"m/golyze.yaml": cachetest.Config("errcheck/unchecked-error: error"),
				"cc":            "#!/bin/sh\nexec " + cc + " -DPOINTER \"$@\"\n",
				"no-flags":      "#!/bin/sh\n",
				"pointer":       "#!/bin/sh\ncase $1 in --cflags) echo -DPOINTER ;; esac\n",
				"from-path":     "#!/bin/sh\ncase $1 in --cflags) cat \"$PKG_CONFIG_PATH/some\" ;; esac\n",
				"number/some":   "\n",
				"pointers/some": "-DPOINTER\n",
			}, tc.files} {
				if err := files.Write(dir); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"cc", "no-flags", "pointer", "from-path"} {
				if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			with := func(env string) cachetest.Runner {
				env = strings.ReplaceAll(env, "DIR", dir)
				return cachetest.Command{Exe: exe, Dir: filepath.Join(dir, cachetest.Main), Env: []string{keptEnv + "=2", "CGO_ENABLED=1", "PKG_CONFIG=" + filepath.Join(dir, "from-path"), env}, Args: []string{cmp.Or(tc.args, "./...")}, Limit: time.Minute}.Run
			}
			base, _ := with(tc.before)(cache)
			if _, err := tc.edit.Apply(dir); err != nil {
				t.Fatal(err)
			}
			runs := cachetest.Compare(cache, t.TempDir(), with(cmp.Or(tc.after, tc.before)))
			if diff := runs.Diff(); diff != "" {
				t.Errorf("the cache changes what golyze reports\n%s", diff)
			}
			if slices.Equal(runs.Fresh, base) {
				t.Errorf("the change leaves what golyze reports as it was:\n%s", strings.Join(base, "\n"))
			}
		})
	}
}
