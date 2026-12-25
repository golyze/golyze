package cli

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/golyze/golyze/internal/cachetest"
)

// cgoRunner skips the test on a machine without a C compiler. It returns a
// function that writes files below a new directory and returns one to run
// golyze there, which keeps its cache.
func cgoRunner(t *testing.T) func(t *testing.T, files cachetest.Files, env ...string) func(args ...string) []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts and paths of Unix")
	}
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Skip(err)
	}
	if _, err := exec.LookPath(strings.TrimSpace(string(out))); err != nil {
		t.Skip("no C compiler:", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return func(t *testing.T, files cachetest.Files, env ...string) func(args ...string) []string {
		t.Helper()
		dir, cache := t.TempDir(), t.TempDir()
		if err := files.Write(dir); err != nil {
			t.Fatal(err)
		}
		return func(args ...string) []string {
			env := append([]string{keptEnv + "=2", "CGO_ENABLED=1"}, env...)
			lines, _ := cachetest.Command{Exe: exe, Dir: dir, Env: env, Args: args, Limit: time.Minute}.Run(cache)
			return strings.Split(strings.TrimSuffix(summarized(strings.Join(lines, "\n")+"\n"), "\n"), "\n")
		}
	}
}

// hasLines reports whether each line starts and goes on as want says.
func hasLines(lines []string, want [][2]string) bool {
	return slices.EqualFunc(lines, want, func(l string, w [2]string) bool {
		return strings.HasPrefix(l, w[0]) && strings.Contains(l, w[1])
	})
}

// Every way in which cgo can fail is a finding in the package, at most one on
// a line, and the package beside it is linted. gcc and clang word some errors
// differently.
func TestRunReportsCgoFailure(t *testing.T) {
	module := cgoRunner(t)
	cgo := func(preamble, code string) string {
		return "package p\n\n/*\n" + preamble + "\n*/\nimport \"C\"\n\n" + code + "\n"
	}
	const call = "func F() int { return int(C.f()) }"
	for _, tc := range []struct {
		name  string
		files cachetest.Files
		env   string
		// want has, for each line about p, how it starts and a part of the
		// rest. Without any, p is linted, as its own finding shows.
		want [][2]string
	}{
		{name: "missing header", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", "func F() int { return int(C.n) }")},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}}},
		{name: "missing header, nothing of C used", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", "")},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}}},
		{name: "C syntax error", files: cachetest.Files{"p/p.go": cgo("void f(void) { return 1 +; }", "func F() { C.f() }")},
			want: [][2]string{{"p/p.go:4:26: cgo: error: expected expression", "(golyze/typecheck)"}}},
		{name: "two errors", files: cachetest.Files{"p/p.go": cgo("#warning careful\nint f(void) { return 1 +; }\nint g(void) { return 1 +; }", call)},
			want: [][2]string{{"p/p.go:5:25:", "error: "}, {"p/p.go:6:25:", "error: "}}},
		{name: "error in a header of the package", files: cachetest.Files{"p/p.go": cgo("int f(void);\n#include \"p.h\"", call), "p/p.h": "int ok;\nint bad = 1 +;\n"},
			want: [][2]string{{"p/p.go:5:1:", "p.h:2:14: error: "}}},
		{name: "undefined name", files: cachetest.Files{"p/p.go": cgo("int f(void);", "func F() int { return int(C.g()) }")},
			want: [][2]string{{"p/p.go:8:27:", "could not determine what C.g refers to"}}},
		// Only the go command runs here, since it knows the user's settings.
		{name: "missing header with a flag that the user allows", files: cachetest.Files{"p/p.go": cgo("#cgo CFLAGS: "+harmlessFlag+"\n#include <nosuch.h>", call)}, env: "CGO_CFLAGS_ALLOW=" + harmlessFlag,
			want: [][2]string{{"p/p.go:5:", "nosuch.h"}}},
		{name: "no C compiler with a flag that the user allows", files: cachetest.Files{"p/p.go": cgo("#cgo CFLAGS: "+harmlessFlag+"\nint f(void);", call)}, env: "CGO_CFLAGS_ALLOW=" + harmlessFlag + "\x00CC=nosuchcc",
			want: [][2]string{{"p/p.go:7:8:", `cgo: C compiler "nosuchcc" not found`}}},
		{name: "missing header with a refused flag for the linker", files: cachetest.Files{"p/p.go": cgo("#cgo LDFLAGS: -fplugin=x.so\n#include <nosuch.h>", call)},
			want: [][2]string{{"p/p.go:5:", "nosuch.h"}}},
		{name: "no C compiler", files: cachetest.Files{"p/p.go": cgo("int f(void);", call)}, env: "CC=nosuchcc",
			want: [][2]string{{"p/p.go:6:8:", `cgo: C compiler "nosuchcc" not found`}}},
		// The go command says only what is wrong with the import.
		{name: "missing header and a missing module", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", call), "p/z.go": "package p\n\nimport \"example.com/none/x\"\n\nvar _ = x.X\n"},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}, {"p/z.go:3:8:", "no required module provides package example.com/none/x"}}},
		{name: "missing header and an import that misses a module", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", call), "p/z.go": "package p\n\nimport \"example.com/m/q\"\n\nvar _ = q.X\n", "q/q.go": "package q\n\nimport \"example.com/none/x\"\n\nvar X = x.X\n"},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}, {"q/q.go:3:8:", "no required module provides package example.com/none/x"}}},
		{name: "size of a C type in another package", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", "type T struct{ X, Y C.int }"), "q/q.go": "package q\n\nimport (\n\t\"unsafe\"\n\n\t\"example.com/m/p\"\n)\n\nvar A [8 - unsafe.Sizeof(p.T{})]byte\n"},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}, {"q/q.go:9:12:", "T needs example.com/m/p, on which cgo failed"}}},
		{name: "constants from the size of a C type", files: cachetest.Files{
			"p/p.go":     cgo("#include <nosuch.h>", "import \"unsafe\"\n\ntype T struct{ X, Y C.int }\n\nconst Size = unsafe.Sizeof(struct{ X C.int }{})"),
			"q/q.go":     "package q\n\nimport (\n\t\"unsafe\"\n\n\t\"example.com/m/p\"\n)\n\nconst (\n\tSize = unsafe.Sizeof(p.T{})\n\tAlign uint8 = uint8(unsafe.Alignof(p.T{}))\n\tOffset = unsafe.Offsetof(p.T{}.Y)\n\tNested = unsafe.Sizeof(Array{})\n\tKnown = unsafe.Sizeof(int64(0)) + unsafe.Alignof(int64(0))\n)\n\ntype Array struct{ A [Size]byte }\n",
			"q/dot/d.go": "package dot\n\nimport (\n\t. \"unsafe\"\n\n\t\"example.com/m/p\"\n)\n\nconst Size = Sizeof(p.T{})\n",
			"q/a/a.go":   "package a\n\nimport \"example.com/m/q\"\n\nvar A [8 - q.Size]byte\n",
			"q/b/b.go":   "package b\n\nimport \"example.com/m/q\"\n\nvar B [4 - q.Align]byte\n",
			"q/c/c.go":   "package c\n\nimport \"example.com/m/q\"\n\nvar C [4 - q.Offset]byte\n",
			"q/d/d.go":   "package d\n\nimport \"example.com/m/q\"\n\nvar D [8 - q.Nested]byte\n",
			"q/e/e.go":   "package e\n\nimport \"example.com/m/p\"\n\nvar E [4 - p.Size]byte\n",
			"q/f/f.go":   "package f\n\nimport \"example.com/m/q/dot\"\n\nvar F [8 - dot.Size]byte\n",
			"q/g/g.go":   "package g\n\nimport \"example.com/m/q/a\"\n\nvar G [0]byte = a.A\n",
			"q/h/h.go":   "package h\n\nimport (\n\t\"errors\"\n\n\t\"example.com/m/q\"\n)\n\nvar H [16 - q.Known]byte\n\nfunc F() { errors.New(\"x\") }\n",
		},
			want: [][2]string{
				{"p/p.go:4:", "nosuch.h"},
				{"q/a/a.go:5:14:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/b/b.go:5:14:", "Align needs example.com/m/p, on which cgo failed"},
				{"q/c/c.go:5:14:", "Offset needs example.com/m/p, on which cgo failed"},
				{"q/d/d.go:5:14:", "Nested needs example.com/m/p, on which cgo failed"},
				{"q/dot/d.go:9:14:", "T needs example.com/m/p, on which cgo failed"},
				{"q/e/e.go:5:14:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/f/f.go:5:16:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/g/g.go:5:19:", "A needs example.com/m/p, on which cgo failed"},
				{"q/h/h.go:11:12:", "(govet/unusedresult)"},
				{"q/q.go:10:9:", "T needs example.com/m/p, on which cgo failed"},
			}},
		{name: "size of a C type and other errors", files: cachetest.Files{
			"p/p.go":     cgo("#include <nosuch.h>", "type T struct{ X, Y C.int }"),
			"q/q.go":     "package q\n\nimport (\n\t. \"unsafe\"\n\n\t\"example.com/m/p\"\n\t\"example.com/m/q/bad\"\n)\n\nconst Size = Sizeof(p.T{})\n\nvar _ = bad.F\n",
			"q/a/a.go":   "package a\n\nimport (\n\t\"example.com/m/q\"\n\t\"example.com/m/q/bad\"\n)\n\nvar A [q.Size]byte\n\nvar _ = bad.F\n",
			"q/b/b.go":   "package b\n\nimport (\n\t\"example.com/m/q\"\n\t\"example.com/m/q/x\"\n)\n\nvar _ = x.X\n\nvar B [q.Size]byte\n",
			"q/bad/b.go": "package bad\n\nfunc F( {}\n",
			"q/s/s.go":   "package s\n\nimport \"example.com/m/q\"\n\nvar S [q.Size]byte\n\nfunc F( {}\n",
			"q/x/x.go":   "package x\n\nvar X Missing\n",
		},
			want: [][2]string{
				{"p/p.go:4:", "nosuch.h"},
				{"q/a/a.go:8:10:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/b/b.go:10:10:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/bad/b.go:3:9:", "(golyze/syntax)"},
				{"q/q.go:10:14:", "T needs example.com/m/p, on which cgo failed"},
				{"q/s/s.go:5:10:", "Size needs example.com/m/p, on which cgo failed"},
				{"q/s/s.go:7:9:", "(golyze/syntax)"},
				{"q/x/x.go:3:7:", "undefined: Missing"},
			}},
		{name: "missing header and an import cycle in a user of its types", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", "type T struct{ X C.int }"), "q/q.go": "package q\n\nimport (\n\t\"example.com/m/p\"\n\t_ \"example.com/m/q\"\n)\n\nvar X = p.T{}.X\n"},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}, {"q/q.go:5:4:", "import cycle not allowed"}, {"q/q.go:8:", "on which cgo failed"}}},
		// The syntax error is reason enough for the users of the C types.
		{name: "Go syntax error and a user of the C types", files: cachetest.Files{"p/p.go": cgo("int f(void);", "type T struct{ X C.int }\n\nfunc F() int { return int(C.f() }"), "q/q.go": "package q\n\nimport \"example.com/m/p\"\n\nvar X = p.T{}.X\n"},
			want: [][2]string{{"p/p.go:10:33:", "missing ',' in argument list (golyze/syntax)"}}},
		// golyze reports no other finding in such files.
		{name: "generated file", files: cachetest.Files{"p/p.go": "// Code generated by x. DO NOT EDIT.\n\n" + cgo("#include <nosuch.h>", "")},
			want: [][2]string{{"p/p.go:6:", "nosuch.h"}}},
		{name: "ignored file", files: cachetest.Files{"p/p.go": cgo("#include <nosuch.h>", ""), "golyze.yaml": "ignores: [p/p.go]\nrules:\n  govet/unusedresult: error\n"},
			want: [][2]string{{"p/p.go:4:", "nosuch.h"}}},
		{name: "cgo in a test", files: cachetest.Files{"p/p.go": "package p\n", "p/p_test.go": cgo("int f(void);", call)},
			want: [][2]string{{"p/p_test.go:6:8:", "go does not support cgo in tests"}}},
		{name: "Go syntax error", files: cachetest.Files{"p/p.go": cgo("int f(void);", "func F() int { return int(C.f() }")},
			want: [][2]string{{"p/p.go:8:33:", "missing ',' in argument list (golyze/syntax)"}}},
		// The Go files need nothing of what fails here.
		{name: "error in a C file", files: cachetest.Files{"p/p.go": cgo("void f(void);", "func F() { C.f() }"), "p/p.c": "void f(void) { return 1 +; }\n"}},
		{name: "missing library", files: cachetest.Files{"p/p.go": cgo("#cgo LDFLAGS: -lnosuch\nvoid f(void);", "func F() { C.f() }")}},
		{name: "refused flag for the linker", files: cachetest.Files{"p/p.go": cgo("#cgo LDFLAGS: -fplugin=x.so\nvoid f(void);", "func F() { C.f() }")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := cachetest.Files{
				"go.mod":     goMod,
				"other/o.go": "package other\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n",
				"p/more.go":  "package p\n\nimport \"errors\"\n\nfunc More() { errors.New(\"x\") }\n",
			}
			maps.Copy(files, tc.files)
			golyze := module(t, files, strings.Split(tc.env, "\x00")...)
			want := tc.want
			if want == nil {
				want = [][2]string{{"p/more.go:5:15:", "(govet/unusedresult)"}}
			}
			want = slices.Concat([][2]string{{"other/o.go:5:12:", "(govet/unusedresult)"}}, want, [][2]string{{"exit code 1", ""}})
			for _, args := range [][]string{{"./..."}, {"./..."}, {"--no-cache", "./..."}, {"p/more.go", "other/o.go"}} {
				want := slices.DeleteFunc(slices.Clone(want), func(w [2]string) bool {
					return strings.HasPrefix(w[0], "q/") && slices.Contains(args, "other/o.go")
				})
				if lines := golyze(args...); !hasLines(lines, want) {
					t.Errorf("%q: want %q, got\n%s", args, want, strings.Join(lines, "\n"))
				}
			}
		})
	}
}

// A flag that the go command refuses and a pkg-config that fails stop the run
// for all packages, each time, with nothing about the others.
func TestRunFailsForCgoFlags(t *testing.T) {
	module := cgoRunner(t)
	pkgConfig := filepath.Join(t.TempDir(), "pkg-config")
	if err := os.WriteFile(pkgConfig, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, line, env, want string }{
		{"refused flag", "CFLAGS: -fplugin=x.so", "", "invalid flag in #cgo CFLAGS: -fplugin=x.so"},
		{"refused package name", "pkg-config: ./x.pc", "", "invalid pkg-config package name: ./x.pc"},
		{"pkg-config fails", "pkg-config: nosuch", "PKG_CONFIG=" + pkgConfig, "pkg-config: exit status 1"},
		{"no pkg-config", "pkg-config: nosuch", "PKG_CONFIG=nosuchpc", `pkg-config: exec: "nosuchpc"`},
		{"refused flag for the linker, when only the go command runs", "LDFLAGS: -fplugin=x.so", "CGO_CFLAGS_DISALLOW=-DX", "invalid flag in #cgo LDFLAGS: -fplugin=x.so"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			golyze := module(t, cachetest.Files{
				"go.mod":     goMod,
				"other/o.go": "package other\n\nimport \"errors\"\n\nfunc F() { errors.New(\"x\") }\n",
				"p/p.go":     "package p\n\n// #cgo " + tc.line + "\n// int f(void);\nimport \"C\"\n\nfunc F() int { return int(C.f()) }\n",
			}, tc.env)
			for range 2 {
				got := strings.Join(golyze("./..."), "\n")
				if !strings.Contains(got, "golyze: cgo example.com/m/p: "+tc.want) || !strings.Contains(got, "exit code 2") || strings.Contains(got, "other/o.go") {
					t.Errorf("want %q and exit code 2 only, got\n%s", tc.want, got)
				}
			}
		})
	}
}

// What cgo lacks is often lacking for the code before the change too, and then
// no run would say that golyze checks nothing of the package.
func TestRunNewReportsCgoFailure(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	repository(t, map[string]string{
		"go.mod":     goMod,
		"p/p.go":     "package p\n\n// #include <nosuch.h>\nimport \"C\"\n\ntype T struct{ X C.int }\n",
		"p/b.go":     "package p\n",
		"q/q.go":     "package q\n\nimport \"example.com/m/p\"\n\nvar X = p.T{}.X\n",
		"other/o.go": "package other\n",
	})
	const (
		inP = "p/p.go:3 golyze/typecheck\n"
		inQ = "q/q.go:5 golyze/typecheck\n"
		noP = "not compared: p (does not type-check at HEAD)\n"
		noQ = "not compared: q (does not type-check at HEAD)\n"
	)
	for _, change := range []map[string]string{{}, {"p/b.go": "package p" + badF}} {
		put(t, change)
		wantSinceHead(t, 1, inP+inQ+noP+noQ+"2 new since HEAD (0 existing not shown)\n")
		wantSinceHead(t, 1, inP+inQ+noP+noQ+"2 new since HEAD (0 existing not shown)\n", "--fix")
		wantSinceHead(t, 1, inQ+noQ+"1 new since HEAD (0 existing not shown)\n", "./q")
		wantSinceHead(t, 1, inP+noP+"1 new since HEAD (0 existing not shown)\n", "p/b.go")
		wantSinceHead(t, 0, "0 new since HEAD (0 existing not shown)\n", "./other")
	}
}

// The cgo tool takes GOMAXPROCS files of a package at once and ends at the first
// that fails. Every run has to name the first in the order of their names.
func TestCgoFailureNamesTheSameFileInEveryRun(t *testing.T) {
	module := cgoRunner(t)
	files := cachetest.Files{
		"go.mod":           goMod,
		"module/z.go":      "package module\n\nimport \"example.com/none/x\"\n\nvar _ = x.X\n",
		"user/u.go":        "package user\n\nimport \"example.com/m/header\"\n\nvar X = header.Tb{}.X\n",
		"header/x_test.go": "package header\n\nimport \"testing\"\n\nfunc TestT(t *testing.T) { t.Log(Ta{}) }\n",
	}
	for _, f := range []string{"a", "b", "c", "d"} {
		file := func(pkg, preamble, code string) {
			files[pkg+"/"+f+".go"] = "package " + pkg + "\n\n" + preamble + "\nimport \"C\"\n\n" + code + "\n"
		}
		file("header", "// #include <nosuch.h>", "type T"+f+" struct{ X C.int }")
		// The go command alone says why this fails, and only the cgo tool why
		// the next does: the go command stops at the import.
		file("allowed", "// #cgo CFLAGS: "+harmlessFlag+"\n// #include <nosuch.h>", "")
		file("module", "// #include <nosuch.h>", "")
		file("names", "// int f(void);", "func F"+f+"() { C.no"+f+"() }")
	}
	files["errors/a.go"] = "package errors\n\n// int f(void);\nimport \"C\"\n\nfunc F() { C.noa() }\n"
	files["errors/b.go"] = "package errors\n\n// #include <nosuch.h>\nimport \"C\"\n"
	files["errors/c.go"] = "package errors\n\n// int f(void) { return 1 +; }\nimport \"C\"\n"
	want := [][2]string{
		{"allowed/a.go:4:", "nosuch.h"},
		{"errors/a.go:6:", "C.noa "},
		{"header/a.go:3:", "nosuch.h"},
		{"module/a.go:3:", "nosuch.h"},
		{"module/z.go:3:8:", "no required module provides package example.com/none/x"},
		{"names/a.go:6:", "C.noa "},
		{"user/u.go:5:", "X needs example.com/m/header, on which cgo failed: a.go:3:"},
		{"exit code 1", ""},
	}
	for _, procs := range []string{"1", "2", "4", ""} {
		t.Run("GOMAXPROCS="+procs, func(t *testing.T) {
			t.Parallel()
			golyze := module(t, files, "GOMAXPROCS="+procs, "CGO_CFLAGS_ALLOW="+harmlessFlag)
			for i := range 10 {
				if lines := golyze("./..."); !hasLines(lines, want) {
					t.Fatalf("run %d: want %q, got\n%s", i, want, strings.Join(lines, "\n"))
				}
			}
		})
	}
}

// These say what a rule sees, which cgo is only a part of. They fall back to the
// file alone when its package does not load, and then know no types of it.
func TestRuleCommandsWithCgoFailure(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	const code = "\n\nfunc F(u %s) string { return u.S }\n\nfunc G() { fmt.Println(1) }\n"
	module(t, map[string]string{
		"go.mod":               goMod,
		"golyze.yaml":          "rules: {}\n",
		"p/p.go":               "package p\n\n// #include <nosuch.h>\nimport \"C\"\n\ntype S struct {\n\tS string\n\tX C.int\n}\n",
		"p/b.go":               "package p" + fmt.Sprintf(code, "S"),
		"q/q.go":               "package q\n\nimport \"example.com/m/p\"" + fmt.Sprintf(code, "p.S") + "\nvar X = p.S{}.X\n",
		".golyze/rules/x.yaml": "message: m\nhint: h\npattern: $x.S\nwhere:\n  x: { type: example.com/m/p.S }\n",
	})
	for _, tc := range []struct {
		file            string
		field, noImport int // the lines of F and G
	}{{"p/b.go", 3, 5}, {"q/q.go", 5, 7}} {
		for line, want := range map[int]string{tc.field: "object: example.com/m/p.S\n", tc.noImport: "object: fmt.Println\n"} {
			arg := fmt.Sprintf("%s:%d", tc.file, line)
			if code, stdout, stderr := run("rule", "ast", arg); code != 0 || stderr != "" || !strings.Contains(stdout, want) {
				t.Errorf("rule ast %s: want %q, got exit %d, stdout\n%sstderr %q", arg, want, code, stdout, stderr)
			}
		}
		if code, stdout, stderr := run("rule", "try", ".golyze/rules/x.yaml", tc.file); code != 0 || !strings.HasPrefix(stdout, tc.file+":") || stderr != "" {
			t.Errorf("rule try on %s: want a match, got exit %d, stdout %q, stderr %q", tc.file, code, stdout, stderr)
		}
	}
}

// The line about an unchanged tree says that nothing new could be found, which a
// cgo failure contradicts.
func TestRunNewReportsCgoFailureInAnUnchangedTree(t *testing.T) {
	cgoRunner(t)
	t.Setenv("CGO_ENABLED", "1")
	repository(t, map[string]string{
		"go.mod":     goMod,
		"p/p.go":     "package p\n\n// #include <nosuch.h>\nimport \"C\"\n",
		"other/o.go": "package other\n",
	})
	for _, format := range []string{"text", "json"} {
		for target, fails := range map[string]bool{"./...": true, "./other": false} {
			code, stdout, stderr := run("run", "--new=HEAD", "--format", format, target)
			if reported := strings.Contains(stdout, "nosuch.h"); reported != fails || (code == 1) != fails {
				t.Errorf("%s of %s: exit %d, stdout %s\nstderr %s", format, target, code, stdout, stderr)
			}
			if said := strings.Contains(stdout+stderr, "nothing to compare"); said == fails {
				t.Errorf("%s of %s: says that there is nothing to compare: %v, want %v\nstdout %s\nstderr %s", format, target, said, !fails, stdout, stderr)
			}
		}
	}
}

// A run after what cgo lacked is installed reports the same as one on an empty
// cache, although no file that golyze knows changed. Packages that need the
// failing one say what is wrong. One that needs none of its C is linted, and has
// its own errors.
func TestRunAfterCgoWorksAgain(t *testing.T) {
	module := cgoRunner(t)
	// All are valid. go/types finds errors in some when the constants have no
	// value: duplicate keys, and the length of an array.
	uses := map[string]string{
		"keys":   "var Names = map[p.Kind]string{p.A: \"a\", p.B: \"b\"}",
		"length": "type T [p.N]int",
		"typ":    "func G() int { return int(p.Get()) }",
		"value":  "func G() p.Kind { return p.B }",
	}
	for _, tc := range []struct{ name, path string }{
		{"package of the module", "example.com/m/p"},
		// Its files never change, so golyze does not hash its API.
		{"package in the module cache", "example.com/dep/p"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			include, modcache := t.TempDir(), t.TempDir()
			failing := `package p

// #cgo CFLAGS: -I` + include + `
// #include <late.h>
import "C"

type Kind int

const (
	A Kind = C.LATE_A
	B Kind = C.LATE_B
)

const N = C.LATE_B

func Get() C.late { return 0 }

func Close() error { return nil }
`
			files := cachetest.Files{"go.mod": goMod}
			var failed, works [][2]string
			if tc.path == "example.com/m/p" {
				files["p/p.go"] = failing
				failed = [][2]string{{"p/p.go:4:", "late.h"}}
			} else {
				const mod = "module example.com/dep\n\ngo 1.21\n"
				if err := (cachetest.Files{
					"example.com/dep@v1.0.0/p/p.go":                 failing,
					"example.com/dep@v1.0.0/go.mod":                 mod,
					"cache/download/example.com/dep/@v/v1.0.0.mod":  mod,
					"cache/download/example.com/dep/@v/v1.0.0.info": `{"Version":"v1.0.0"}`,
				}).Write(modcache); err != nil {
					t.Fatal(err)
				}
				// go takes a module without this for one that it has yet to fetch.
				sum, err := dirhash.HashDir(filepath.Join(modcache, "example.com/dep@v1.0.0"), "example.com/dep@v1.0.0", dirhash.Hash1)
				if err != nil {
					t.Fatal(err)
				}
				if err := (cachetest.Files{"cache/download/example.com/dep/@v/v1.0.0.ziphash": sum}).Write(modcache); err != nil {
					t.Fatal(err)
				}
				files["go.mod"] += "\nrequire example.com/dep v1.0.0\n"
			}
			const unused = "govet/unusedresult"
			for name, code := range uses {
				files[name+"/u.go"] = fmt.Sprintf("package %s\n\nimport (\n\t\"errors\"\n\n\t\"%s\"\n)\n\nfunc F() { errors.New(\"x\") }\n\n%s\n", name, tc.path, code)
				failed = append(failed, [2]string{name + "/u.go:11:", " needs " + tc.path + ", on which cgo failed: p.go:4:"})
				works = append(works, [2]string{name + "/u.go:9:", unused})
			}
			files["sound/u.go"] = "package sound\n\nimport (\n\t\"errors\"\n\n\t\"" + tc.path + "\"\n)\n\nfunc F() error { errors.New(\"x\"); return p.Close() }\n"
			files["own/u.go"] = "package own\n\nimport \"" + tc.path + "\"\n\nfunc F() error { missing(); return p.Close() }\n"
			for _, want := range []*[][2]string{&failed, &works} {
				*want = append(*want, [2]string{"sound/u.go:9:", unused}, [2]string{"own/u.go:5:", "undefined: missing"})
				slices.SortFunc(*want, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
				*want = append(*want, [2]string{"exit code 1", ""})
			}
			golyze := module(t, files, "GOMODCACHE="+modcache, "GOFLAGS=-mod=mod", "GOPROXY=off", "GOSUMDB=off")
			check := func(step string, want [][2]string) {
				t.Helper()
				for _, args := range [][]string{{"./..."}, {"./..."}, {"--no-cache", "./..."}} {
					if lines := golyze(args...); !hasLines(lines, want) {
						t.Errorf("%s, %q: want %q, got\n%s", step, args, want, strings.Join(lines, "\n"))
					}
				}
			}
			check("without the header", failed)
			if err := (cachetest.Files{"late.h": "#define LATE_A 1\n#define LATE_B 2\ntypedef int late;\n"}).Write(include); err != nil {
				t.Fatal(err)
			}
			check("with the header", works)
		})
	}
}

// The name of a package is reported in its external test while cgo fails on the
// package, and in the first of its files otherwise, although golyze checks
// cgo's output instead of them.
func TestPackageNamingWithCgo(t *testing.T) {
	module := cgoRunner(t)
	include := t.TempDir()
	files := cachetest.Files{
		"go.mod":      goMod,
		"golyze.yaml": "rules:\n  revive/package-naming: error\n",
		"p/x_test.go": "package bad_name_test\n",
	}
	files["p/c0.go"] = "package bad_name\n\n// #cgo CFLAGS: -I" + include + "\n// #include <late.h>\nimport \"C\"\n\nvar _ = C.LATE\n"
	for i := range 5 {
		files[fmt.Sprintf("p/c%d.go", i+1)] = "package bad_name\n\n// #define N 1\nimport \"C\"\n\nvar _ = C.N\n"
	}
	golyze := module(t, files)
	check := func(step string, want [][2]string) {
		t.Helper()
		for _, args := range [][]string{{"./..."}, {"./..."}, {"--no-cache", "./..."}, {"--no-cache", "./..."}, {"--no-cache", "./..."}} {
			if lines := golyze(args...); !hasLines(lines, want) {
				t.Errorf("%s, %q: want %q, got\n%s", step, args, want, strings.Join(lines, "\n"))
			}
		}
	}
	check("without the header", [][2]string{{"p/c0.go:4:", "late.h"}, {"p/x_test.go:1:", "revive/package-naming"}, {"exit code 1", ""}})
	if err := (cachetest.Files{"late.h": "#define LATE 1\n"}).Write(include); err != nil {
		t.Fatal(err)
	}
	check("with the header", [][2]string{{"p/c0.go:1:", "revive/package-naming"}, {"exit code 1", ""}})
}
