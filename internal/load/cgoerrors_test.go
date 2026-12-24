package load

import (
	"path/filepath"
	"slices"
	"testing"
)

// The problems have the forms that gcc, clang, cgo and the go command use.
func TestCgoErrors(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "p")
	p := &Package{PkgPath: "example.com/m/p", Dir: dir, Sources: []string{filepath.Join(dir, "a.go"), filepath.Join(dir, "b.go")}}
	for _, tc := range []struct {
		name, problem string
		want          []string
	}{
		{"gcc", "# example.com/m/p\np/a.go:3:11: fatal error: nosuch.h: No such file or directory\n    3 | // #include <nosuch.h>\n      |           ^~~~~~~~~~\ncompilation terminated.\n",
			[]string{"a.go:3:11: fatal error: nosuch.h: No such file or directory"}},
		{"clang", "# example.com/m/p\np/a.go:3:11: fatal error: 'nosuch.h' file not found\n    3 |  #include <nosuch.h>\n      |           ^~~~~~~~~~\n1 error generated.\n",
			[]string{"a.go:3:11: fatal error: 'nosuch.h' file not found"}},
		{"header, gcc", "In file included from " + dir + "/inner.h:1,\n                 from " + dir + "/b.go:4:\n/usr/include/x.h:7:2: error: #error no\n    7 | #error no\n/usr/include/x.h:9:2: error: #error more\n",
			[]string{"b.go:4: /usr/include/x.h:7:2: error: #error no", "b.go:4: /usr/include/x.h:9:2: error: #error more"}},
		{"header, clang", "In file included from p/b.go:4:\nIn file included from ./inner.h:1:\n/usr/include/x.h:7:2: error: no\n./inner.h:2:1: note: expanded here\np/a.go:9:1: warning: careful\n",
			[]string{"b.go:4: /usr/include/x.h:7:2: error: no"}},
		{"names", "# example.com/m/p\n" + dir + "/b.go:6:27: could not determine what C.g refers to\np/a.go:7:2: could not determine what C.h refers to\np/a.go:7:2: could not determine what C.h refers to\n",
			[]string{"b.go:6:27: could not determine what C.g refers to", "a.go:7:2: could not determine what C.h refers to"}},
		{"file of the same name elsewhere", "other/a.go:3:1: error: no\n", []string{"other/a.go:3:1: error: no"}},
		{"compiler", "# runtime/cgo\ncgo: C compiler \"cc\" not found\n", []string{"C compiler \"cc\" not found"}},
		{"no place", "gcc: error: unrecognized command-line option '-x'\ncgo: no output\n",
			[]string{"gcc: error: unrecognized command-line option '-x'; cgo: no output"}},
		{"nothing", "", []string{"the go command wrote no Go files for this package; an error in what the package imports can be the reason"}},
	} {
		var got []string
		for _, e := range cgoErrors(p, root, tc.problem) {
			got = append(got, e.Error())
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestFromCgo(t *testing.T) {
	for problem, want := range map[string]bool{
		"# example.com/m/p\np/a.go:3:11: fatal error: no\n":                        true,
		"# example.com/m/p\nld: library 'x' not found\n":                           true,
		"# example.com/m/p\n# [pkg-config --cflags  -- x]\n/x.pc:3:1: error: no\n": false,
		"invalid flag in #cgo CFLAGS: -fplugin=a:1:2: x (see https://go.dev)":      false,
		"no required module provides package x; to add it:\n\tgo get x":            false,
	} {
		if got := fromCgo(problem); got != want {
			t.Errorf("%q: got %v, want %v", problem, got, want)
		}
	}
}
