package main

import (
	"fmt"
	"strings"

	"github.com/golyze/golyze/internal/cachetest"
)

// tree is a set of files to lint. Each uses one of the ways in which golyze, go
// or the C compiler come to read a file. HOME is the directory home in it.
type tree struct {
	name    string
	files   cachetest.Files
	links   map[string]string // from a path to its target
	targets []string
	env     []string // %s is the root of the tree
	config  string
	cgo     bool
	goRules bool // golyze builds itself with its rules, for which it needs its source
}

func trees() []tree {
	deprecated := func(pkg string) string {
		return "package " + pkg + "\n\nimport \"strings\"\n\nfunc F() string { return strings.Title(\"x\") }\n"
	}
	mod := func(name string) string { return "module example.com/" + name + "\n\ngo 1.27\n" }
	base := cachetest.Module()
	workspace := cachetest.Module()
	workspace["go.work"] = "go 1.27\n\nuse ./m\n\nreplace example.com/lib => ./lib\n"
	vendored := cachetest.Files{
		"m/go.mod":                      "module example.com/m\n\ngo 1.27\n\nrequire example.com/lib v1.0.0\n",
		"m/a.go":                        "package m\n\nimport \"example.com/lib\"\n\nfunc F() { lib.F() }\n",
		"m/vendor/modules.txt":          "# example.com/lib v1.0.0\n## explicit; go 1.27\nexample.com/lib\n",
		"m/vendor/example.com/lib/l.go": "package lib\n\nfunc F() {}\n",
	}

	// go treats the names of directories in three ways: those with "testdata"
	// or a leading "_" or "." are in no pattern, and an embedded directory
	// leaves out what starts with "_" or ".".
	embed := cachetest.Files{"m/go.mod": mod("m")}
	for i, dir := range []string{"plain", "testdata", "_under", ".dot"} {
		p := fmt.Sprintf("m/e%d/", i)
		embed[p+"e.go"] = fmt.Sprintf("package e%d\n\nimport \"embed\"\n\n//go:embed %s\nvar D embed.FS\n\n//go:embed all:%s/*\nvar All embed.FS\n", i, dir, dir)
		embed[p+dir+"/a.txt"] = "a\n"
		embed[p+dir+"/sub/b.txt"] = "b\n"
	}

	cgo := func(flags, include string) string {
		return fmt.Sprintf("package c\n\n/*\n%s\n#include %s\n*/\nimport \"C\"\n\nfunc F() int { var r C.result; return int(r) }\n", flags, include)
	}
	const header = "#define VERSION 1\n#if VERSION == 1\ntypedef int result;\n#else\ntypedef struct { int x; } result;\n#endif\n"

	return []tree{
		{name: "module", files: base, config: cachetest.ManyConfig()},
		{name: "testdata", files: base, config: cachetest.Config(cachetest.Deprecated), targets: []string{"./testdata/..."}},
		{name: "workspace", files: workspace, config: cachetest.Config(cachetest.Deprecated)},
		{name: "vendor", files: vendored, config: cachetest.Config(cachetest.Deprecated)},
		{name: "embed", files: embed, config: cachetest.Config(cachetest.Deprecated)},
		{name: "constraint", config: cachetest.Config(cachetest.Deprecated), files: cachetest.Files{
			"m/go.mod": mod("m"), "m/a.go": "package m\n",
			"m/b/b.go": "//go:build never\n\n" + deprecated("b"),
			"m/c/c.go": "package c\n", "m/c/never.go": "//go:build never\n\n" + deprecated("c"),
		}},
		{name: "links", config: cachetest.Config(cachetest.Deprecated), files: cachetest.Files{
			"m/go.mod": mod("m"), "m/a/a.go": "package a\n", "gen/there.go": deprecated("a"),
		}, links: map[string]string{"m/a/there.go": "../../gen/there.go", "m/dir": "../gen"}},
		{name: "dangling link", config: cachetest.Config(cachetest.Deprecated), files: cachetest.Files{
			"m/go.mod": mod("m"), "m/d/d.go": "package d\n",
		}, links: map[string]string{"m/d/gone.go": "../../gen/gone.go"}},
		{name: "rules directory", config: cachetest.Config(cachetest.Deprecated), targets: []string{"./.golyze/rules/..."}, files: cachetest.Files{
			"m/go.mod": mod("m"), "m/.golyze/rules/x/x.go": deprecated("x"),
		}},
		{name: "cgo", cgo: true, config: cachetest.Config(cachetest.Deprecated), files: cachetest.Files{
			"m/go.mod": mod("m"), "m/c/c.go": cgo("#cgo CFLAGS: -I${SRCDIR}/../include", "\"v.h\""), "m/include/v.h": "#include \"w.h\"\n", "m/include/w.h": header,
		}},
		{name: "pkg-config", cgo: true, config: cachetest.Config(cachetest.Deprecated), env: []string{"PKG_CONFIG_PATH=%s/pc"}, files: cachetest.Files{
			"m/go.mod": mod("m"), "m/c/c.go": cgo("#cgo pkg-config: foo", "<v.h>"), "inc1/v.h": header, "inc2/v.h": strings.Replace(header, "VERSION 1", "VERSION 2", 1),
			"pc/foo.pc": "Name: foo\nDescription: foo\nVersion: 1\nRequires: bar\nCflags: -I${pcfiledir}/../inc1\n", "pc/bar.pc": "Name: bar\nDescription: bar\nVersion: 1\nCflags: -DBAR=1\n",
		}},
		{name: "linter files", files: cachetest.Files{
			"m/go.mod": mod("m"), "m/a/a.go": "// Package a is.\npackage a\n\n// F is.\nfunc F(x int) bool { return x == x }\n\nfunc NoDoc() {}\n",
			"m/_ruleguard/rules.go":   "//go:build ruleguard\n\npackage gorules\n\nimport \"github.com/quasilyte/go-ruleguard/dsl\"\n\nfunc selfCompare(m dsl.Matcher) {\n\tm.Match(`$x != $x`).Report(`self comparison`)\n}\n",
			"m/other/.godoclint.yaml": "default: none\nenable:\n  - require-doc\n",
		}, config: "rules:\n  godoclint/pkg-doc: error\n  revive/package-directory-mismatch: error\n  gocritic/ruleguard:\n    level: error\n    options:\n      rules: _ruleguard/rules.go\n"},
	}
}
