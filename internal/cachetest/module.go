package cachetest

import (
	"fmt"
	"slices"
	"strings"
)

// Main is the directory of the module that golyze lints in the files of Module.
const Main = "m"

// Module returns a module with the parts whose edits have led to stale
// results: a module that `replace` takes from a directory, packages that only
// an import reaches because they are in testdata or in a directory that starts
// with "_", an embedded file, a package imported for its side effects, and types that a
// package reaches through another one. It has no golyze.yaml: see Config.
func Module() Files {
	// Adding a deprecated `func (T) Close()` in another file of the package makes
	// `t.Close()` a finding.
	closer := func(pkg string) string {
		return "package " + pkg + "\n\ntype E struct{}\n\nfunc (E) Close() {}\n\ntype T struct{ E }\n"
	}
	closes := func(pkg, path string) string {
		return fmt.Sprintf("package %s\n\nimport %q\n\nfunc F() { var t %s.T; t.Close() }\n", pkg, path, path[strings.LastIndex(path, "/")+1:])
	}
	return Files{
		"m/go.mod":                  "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n",
		"m/.golyze/rules/impl.yaml": "message: \"{x} is an I.\"\nhint: Pass something else.\npattern: use($x)\nwhere:\n  x: { implements: example.com/m/b.I }\n",

		// a is what b shows of it to c, d and x.
		"m/a/a.go":      "package a\n\ntype X struct {\n\tN int\n\tS string\n}\n\nfunc (X) Old() {}\n\ntype K int\n\nconst (\n\tA K = iota\n\tB\n)\n",
		"m/b/b.go":      "package b\n\nimport \"example.com/m/a\"\n\ntype T struct{ F a.X }\n\nfunc New() T { return T{F: a.X{N: 1}} }\n\ntype S struct{}\n\nfunc (S) M() {}\n\ntype I interface{ M() }\n",
		"m/b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) { t.Log(New()) }\n",
		"m/c/c.go":      "package c\n\nimport \"example.com/m/b\"\n\nfunc use(any) {}\n\nfunc F() { use(b.S{}) }\n\nfunc G() { b.New().F.Old() }\n",
		"m/d/d.go":      "package d\n\nimport _ \"example.com/m/a\"\n\nfunc F(s []int) { s = append(s, 1) }\n",
		"m/x/x_test.go": "package x_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/a\"\n)\n\nfunc TestK(t *testing.T) {\n\tswitch k := a.B; k {\n\tcase a.A:\n\t\tt.Fail()\n\t}\n}\n",

		"m/embed/embed.go":  "package embed\n\nimport _ \"embed\"\n\n//go:embed data.txt\nvar Data string\n",
		"m/embed/data.txt":  "data\n",
		"m/remove/r.go":     "package remove\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n",
		"m/usest/u.go":      closes("usest", "example.com/m/testdata/t"),
		"m/usesx/u.go":      strings.Replace(closes("usesx", "example.com/m/_x"), "_x.T", "x.T", 1),
		"m/useslib/u.go":    closes("useslib", "example.com/lib"),
		"m/testdata/t/t.go": closer("t"),
		"m/testdata/t/f.go": "package t\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n",
		"m/_x/x.go":         closer("x"),
		"lib/go.mod":        "module example.com/lib\n\ngo 1.27\n",
		"lib/lib.go":        closer("lib"),
		// Another version of lib.
		"lib2/go.mod": "module example.com/lib\n\ngo 1.27\n",
		"lib2/lib.go": "package lib\n\ntype T struct{}\n\n// Deprecated: use another.\nfunc (T) Close() {}\n",
	}
}

// Closer is a file that gives T in a package of Module a deprecated method.
func Closer(pkg string) string {
	return "package " + pkg + "\n\n// Deprecated: use another.\nfunc (T) Close() {}\n"
}

// Deprecated turns on the rule whose findings most edits of Module change.
const Deprecated = "staticcheck/SA1019: error"

// Many are the rules of a configuration in which one rule can hide that another
// one is stale: some make golyze analyze a package that it would skip.
var Many = []string{
	Deprecated,
	"govet/copylocks: error",
	"govet/shadow: error",
	"local/impl: error",
	"staticcheck/SA4006: error",
	"unused/unused-object: error",
}

// Config is a golyze.yaml with rules only.
func Config(rules ...string) string {
	return "rules:\n  " + strings.Join(rules, "\n  ") + "\n"
}

// ManyConfig is a golyze.yaml with golyze:recommended, Many and rules.
func ManyConfig(rules ...string) string {
	all := slices.Concat(Many, rules)
	slices.Sort(all)
	return "extends: [golyze:recommended]\n" + Config(slices.Compact(all)...)
}
