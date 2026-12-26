package load

import (
	"context"
	"errors"
	gobuild "go/build"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const cgoFile = "package %s\n\n// #define VAL 7\nimport \"C\"\n\nconst V = C.VAL\n"

func cgoSource(pkg string) string { return strings.Replace(cgoFile, "%s", pkg, 1) }

func TestScanCgoDirs(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":                     "module example.com/m\n\ngo 1.21\n",
		"a/a.go":                     cgoSource("a"),
		"a/plain.go":                 "package a\n",
		"deep/x/y/y.go":              "package y\n\n/*\n#include <stdlib.h>\n*/\nimport \"C\"\n",
		"grouped/g.go":               "package grouped\n\nimport (\n\t\"os\"\n\n\t// #define X 1\n\t\"C\"\n)\n",
		"plain/p.go":                 "package plain\n\n// import \"C\" in a comment\nvar s = `\nimport \"C\"`\n",
		"testonly/t.go":              "package testonly\n",
		"testonly/t_test.go":         cgoSource("testonly"),
		"ignored/i.go":               "//go:build ignore\n\n" + cgoSource("ignored"),
		"windows/w_windows.go":       cgoSource("windows"),
		"testdata/td/td.go":          cgoSource("td"),
		"vendor/example.com/v/v.go":  cgoSource("v"),
		"_under/u.go":                cgoSource("u"),
		".hidden/h.go":               cgoSource("h"),
		"nested/go.mod":              "module example.com/nested\n\ngo 1.21\n",
		"nested/n.go":                cgoSource("nested"),
		"tagged/tagged.go":           "//go:build special\n\n" + cgoSource("tagged"),
		"tagged/tagged_fallback.go":  "//go:build !special\n\npackage tagged\n",
		"onlyfile/_skipped.go":       cgoSource("onlyfile"),
		"onlyfile/.also_skipped.go":  cgoSource("onlyfile"),
		"onlyfile/onlyfile_plain.go": "package onlyfile\n",
	})
	ctxt := gobuild.Default
	ctxt.GOOS, ctxt.GOARCH, ctxt.CgoEnabled = "linux", "amd64", true
	got := scanCgoDirs(root, nil, &ctxt)
	if want := []string{"a", filepath.Join("deep", "x", "y"), "grouped"}; !slices.Equal(got, want) {
		t.Errorf("scan: got %q, want %q", got, want)
	}
	ctxt.BuildTags = []string{"special"}
	got = scanCgoDirs(root, []string{"./tagged", "./a/..."}, &ctxt)
	if want := []string{"a", "tagged"}; !slices.Equal(got, want) {
		t.Errorf("scan with tags and patterns: got %q, want %q", got, want)
	}
	if got := scanCgoDirs(root, []string{"./...", "example.com/m/a"}, &ctxt); got != nil {
		t.Errorf("scan with an import path pattern: got %q, want nothing", got)
	}
}

// TestListMissing checks that the packages a speculation does not cover,
// or covers without producing their files, still get cgo's files from a
// listing of their own, and that a package it wrongly includes changes
// nothing.
func TestListMissing(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list and the C compiler")
	}
	cc, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		t.Skip(err)
	}
	if _, err := exec.LookPath(strings.TrimSpace(string(cc))); err != nil {
		t.Skip("no C compiler:", err)
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n",
		"a/a.go": cgoSource("a"),
		"b/b.go": cgoSource("b"),
		"c/c.go": "package c\n",
	})
	o := Options{Dir: root, CgoDir: t.TempDir(), Env: Env(map[string]string{"CGO_ENABLED": "1"})}
	g, err := Load(o)
	if err != nil {
		t.Fatal(err)
	}
	var pkgs []*Package
	for _, name := range []string{"a", "b"} {
		p := g.ByID["example.com/m/"+name]
		if p == nil || !p.Cgo || !p.Built().Compiled {
			t.Fatalf("package %s: %+v", name, p)
		}
		pkgs = append(pkgs, p)
	}
	listed, err := listCompiled(context.Background(), o, pkgPaths(pkgs), false, func() {})
	if err != nil {
		t.Fatal(err)
	}
	want := listed.files
	for _, p := range pkgs {
		if len(want[p.PkgPath]) < 2 {
			t.Fatalf("%s: go list -compiled gave %q, want cgo's files", p.PkgPath, want[p.PkgPath])
		}
	}
	finished := func(files map[string][]string, err error) func() *speculation {
		return func() *speculation {
			s := newSpeculation(root, []string{"a", "b"}, func() {})
			s.files, s.err = files, err
			close(s.done)
			return s
		}
	}
	for _, tc := range []struct {
		name    string
		spec    func() *speculation
		covered int
	}{
		{"none", func() *speculation { return nil }, 0},
		{"misses b, includes c", func() *speculation { return startSpeculation(o, root, []string{"a", "c"}) }, 1},
		{"failed", finished(nil, errors.New("go list failed")), 2},
		{"listed without files", finished(map[string][]string{}, nil), 2},
		{"listed a only", finished(map[string][]string{"example.com/m/a": want["example.com/m/a"]}, nil), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := tc.spec()
			defer spec.stop()
			reach := spec.reach(g)
			if n := len(slices.DeleteFunc(slices.Clone(pkgs), func(p *Package) bool { return !reach[p] })); n != tc.covered {
				t.Fatalf("the speculation covers %d packages, want %d", n, tc.covered)
			}
			got, err := listMissing(context.Background(), o, g, pkgs, spec, func() {})
			if err != nil {
				t.Fatal(err)
			}
			if len(got.files) != len(pkgs) {
				t.Errorf("listed %d packages, want %d: %q", len(got.files), len(pkgs), got.files)
			}
			for _, p := range pkgs {
				if !slices.Equal(got.files[p.PkgPath], want[p.PkgPath]) {
					t.Errorf("%s: got %q, want %q", p.PkgPath, got.files[p.PkgPath], want[p.PkgPath])
				}
			}
		})
	}
}

// TestSpeculationStopsWhenBuilding checks that a speculation on a build
// cache without cgo's output stops at go list's first command, leaving the
// packages to compileCgo's race, instead of compiling their C code.
func TestSpeculationStopsWhenBuilding(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n",
		"a/a.go": cgoSource("a"),
	})
	o := Options{Dir: root, Env: Env(map[string]string{"CGO_ENABLED": "1", "GOCACHE": t.TempDir()})}
	s := startSpeculation(o, root, []string{"a"})
	defer s.stop()
	<-s.done
	select {
	case <-s.building:
	default:
		t.Fatal("go list built nothing on an empty build cache")
	}
	if s.err == nil {
		t.Errorf("the speculation ran to the end: %q", s.files)
	}
}

// TestSpeculateWhen checks that the early listing starts only on a run
// that asks for it and has a build cache to read cgo's files from.
func TestSpeculateWhen(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.21\n",
		"a/a.go": cgoSource("a"),
	})
	cache := t.TempDir()
	env := func(gocache string) []string {
		return Env(map[string]string{"CGO_ENABLED": "1", "GOCACHE": gocache})
	}
	for _, tc := range []struct {
		name  string
		o     Options
		start bool
	}{
		{"first run", Options{Dir: root, Env: env(cache), EarlyCgo: true}, true},
		{"not asked", Options{Dir: root, Env: env(cache)}, false},
		{"no build cache", Options{Dir: root, Env: env(filepath.Join(cache, "missing")), EarlyCgo: true}, false},
		{"build cache off", Options{Dir: root, Env: env("off"), EarlyCgo: true}, false},
		{"cgo off", Options{Dir: root, Env: Env(map[string]string{"CGO_ENABLED": "0", "GOCACHE": cache}), EarlyCgo: true}, false},
	} {
		s := speculate(tc.o, hasBuildCache(tc.o))
		if (s != nil) != tc.start {
			t.Errorf("%s: started %v, want %v", tc.name, s != nil, tc.start)
		}
		s.stop()
	}
}
