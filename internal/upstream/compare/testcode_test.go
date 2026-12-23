package main

import (
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/golyze/golyze/internal/upstream"
	"github.com/golyze/golyze/internal/upstream/findings"
)

func TestTestCode(t *testing.T) {
	const m = "example.com/up"
	dir := t.TempDir()
	for name, data := range map[string]string{
		"up.go": "package up\n",
		// Packages that import each other from src or from the directory itself.
		"alpha/testdata/src/a/a.go": "package a\n\nimport _ \"b\"\n",
		"alpha/testdata/src/b/b.go": "package b\n",
		"beta/testdata/a/a.go":      "package a\n\nimport _ \"sub\"\n",
		"beta/testdata/sub/sub.go":  "package sub\n",
		// Files that are no package together, next to some that are one.
		"gamma/testdata/one.go":      "package p\n\nfunc F() {}\n",
		"gamma/testdata/two.go":      "package p\n\nfunc F() {}\n",
		"gamma/testdata/both/one.go": "package p\n\nfunc F() {}\n",
		"gamma/testdata/both/two.go": "package p\n\nfunc G() {}\n",
		// A module, and archives.
		"delta/testdata/go.mod":          "module example.com/delta\n",
		"delta/testdata/d.go":            "package delta\n",
		"delta/testdata/inner/go.mod":    "module example.com/inner\n",
		"delta/testdata/inner/i.go":      "package inner\n",
		"delta/testdata/empty/go.mod":    "module example.com/empty\n",
		"epsilon/testdata/script.txtar":  "comment\n-- go.mod --\nmodule example.com/script\n-- s.go --\npackage s\n-- ../out.go --\npackage out\n",
		"epsilon/testdata/words.txt":     "no archive\n",
		"epsilon/testdata/golden.golden": "package golden\n",
		"left/testdata/l.go":             "package l\n",
	} {
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	src := upstream.Source{Path: m, Version: "v1.0.0", Dir: dir}
	dirs, files, err := testCode(src, upstream.Scope{LeaveOut: []string{"left"}})
	if err != nil {
		t.Fatal(err)
	}
	wantDirs := []findings.TestCode{
		{Name: "example.com/up@v1.0.0/delta/testdata", Dir: "modules/2"},
		{Name: "example.com/up@v1.0.0/delta/testdata/inner", Dir: "modules/2/inner"},
		{Name: "example.com/up@v1.0.0/epsilon/testdata/script", Dir: "modules/3"},
		{Name: "example.com/up@v1.0.0", Dir: "gopath/0/src", GOPATH: "gopath/0"},
		{Name: "example.com/up@v1.0.0 (2)", Dir: "gopath/1/src", GOPATH: "gopath/1"},
	}
	if !reflect.DeepEqual(dirs, wantDirs) {
		t.Errorf("got\n%+v\nwant\n%+v", dirs, wantDirs)
	}
	wantFiles := []string{
		"gopath/0/src/a/a.go",
		"gopath/0/src/b/b.go",
		"gopath/0/src/example.com/up/gamma/tests/both/one.go",
		"gopath/0/src/example.com/up/gamma/tests/both/two.go",
		"gopath/0/src/example.com/up/gamma/tests/one/one.go",
		"gopath/0/src/example.com/up/gamma/tests/two/two.go",
		"gopath/1/src/a/a.go",
		"gopath/1/src/sub/sub.go",
		"modules/2/d.go",
		"modules/2/empty/go.mod",
		"modules/2/go.mod",
		"modules/2/inner/go.mod",
		"modules/2/inner/i.go",
		"modules/3/go.mod",
		"modules/3/s.go",
	}
	if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, wantFiles) {
		t.Errorf("got\n%q\nwant\n%q", got, wantFiles)
	}
}
