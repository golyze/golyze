package engine

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/golyze/golyze/internal/cachetest"
	"github.com/golyze/golyze/internal/config"
)

// A package that does not parse reports its errors when it is a target.
// Otherwise the targets that import it say so, or the run would pass without
// having analyzed them.
func TestSyntaxErrorOutsideTargets(t *testing.T) {
	const (
		module    = "module example.com/m\n\ngo 1.27\n"
		replacing = module + "\nrequire example.com/lib v0.0.0\n\nreplace example.com/lib => ../lib\n"
		library   = "module example.com/lib\n\ngo 1.27\n"

		a      = "package a\n\nimport \"example.com/m/b\"\n\nvar F = b.F\n"
		broken = "package b\n\nfunc F( {}\n"
		why    = "b.go:3:9: expected ')', found '{')"
		ofB    = "golyze/typecheck could not import example.com/m/b (syntax error in example.com/m/b: " + why
	)
	for name, tc := range map[string]struct {
		files    map[string]string
		patterns []string
		want     []string
	}{
		"a replaced module": {
			files: map[string]string{"m/go.mod": replacing, "lib/go.mod": library, "lib/b.go": strings.Replace(broken, "package b", "package lib", 1),
				"m/a/a.go": "package a\n\nimport \"example.com/lib\"\n\nvar F = lib.F\n"},
			patterns: []string{"./..."},
			want:     []string{"a/a.go:3:8 golyze/typecheck could not import example.com/lib (syntax error in example.com/lib: " + why},
		},
		"a package outside the targets": {
			files:    map[string]string{"m/go.mod": module, "m/a/a.go": a, "m/b/b.go": broken},
			patterns: []string{"./a"},
			want:     []string{"a/a.go:3:8 " + ofB},
		},
		"behind another package outside the targets": {
			files: map[string]string{"m/go.mod": module, "m/a/a.go": a,
				"m/b/b.go": "package b\n\nimport \"example.com/m/c\"\n\nfunc F(c.T) {}\n",
				"m/c/c.go": "package c\n\ntype T int\n\nfunc F( {}\n"},
			patterns: []string{"./a"},
			want: []string{"a/a.go:3:8 golyze/typecheck could not import example.com/m/b " +
				"(syntax error in example.com/m/c: c.go:5:9: expected ')', found '{')"},
		},
		"in an external test": {
			files: map[string]string{"m/go.mod": module, "m/a/a.go": "package a\n", "m/b/b.go": broken,
				"m/a/a_test.go": "package a_test\n\nimport \"example.com/m/b\"\n\nvar F = b.F\n"},
			patterns: []string{"./a"},
			want:     []string{"a/a_test.go:3:8 " + ofB},
		},
		"a target": {
			files:    map[string]string{"m/go.mod": module, "m/a/a.go": a, "m/b/b.go": broken},
			patterns: []string{"./..."},
			want:     []string{"b/b.go:3:9 golyze/syntax expected ')', found '{'"},
		},
		"without a package name": {
			files:    map[string]string{"m/go.mod": module, "m/a/a.go": a, "m/b/b.go": "pakage b\n"},
			patterns: []string{"./a"},
			want: []string{"a/a.go:3:8 golyze/typecheck could not import example.com/m/b " +
				"(syntax error in example.com/m/b: b.go:1:1: expected 'package', found pakage)"},
		},
		"a target without a package name": {
			files:    map[string]string{"m/go.mod": module, "m/a/a.go": a, "m/b/b.go": ""},
			patterns: []string{"./..."},
			want:     []string{"b/b.go:1:1 golyze/syntax expected 'package', found 'EOF'"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeTree(t, root, tc.files)
			dir := filepath.Join(root, "m")
			writeTree(t, dir, map[string]string{".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n"})
			cfg, err := config.Load(filepath.Join(dir, ".golyze.yaml"), Presets)
			if err != nil {
				t.Fatal(err)
			}
			res, err := Run(Options{Dir: dir, Patterns: tc.patterns, Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, is := range res.Issues {
				rel, _ := filepath.Rel(dir, is.Pos.Filename)
				got = append(got, filepath.ToSlash(rel)+strings.TrimPrefix(is.Pos.String(), is.Pos.Filename)+" "+is.Rule+" "+is.Text)
			}
			if !slices.Equal(got, tc.want) || len(res.Errors) > 0 {
				t.Errorf("got\n%s\nwant\n%s\nerrors %v", strings.Join(got, "\n"), strings.Join(tc.want, "\n"), res.Errors)
			}
		})
	}
}

// An importer quotes the error, so no result must outlive an edit that moves
// or fixes it, in files that the importer does not hold.
func TestSyntaxErrorOutsideTargetsCached(t *testing.T) {
	dir, cacheDir := t.TempDir(), t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.27\n",
		".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
		"a/a.go":       "package a\n\nimport \"example.com/m/b\"\n\nfunc F(x b.T) bool { return x == x }\n",
		"b/b.go":       "package b\n\nimport \"example.com/m/c\"\n\ntype T = c.T\n",
	})
	const sound = "package c\n\ntype T int\n"
	for _, tc := range []struct{ c, want string }{
		{sound, "a/a.go:5:29 staticcheck/SA4000"},
		{sound + "\nfunc F( {}\n", "c.go:5:9"},
		{sound + "\n\nfunc F( {}\n", "c.go:6:9"},
		{sound, "a/a.go:5:29 staticcheck/SA4000"},
	} {
		writeTree(t, dir, map[string]string{"c/c.go": tc.c})
		for _, run := range []string{"after the edit", "without a change"} {
			got, _ := cachetest.Check(t, run, cacheDir, func(cacheDir string) ([]string, string) {
				out, log, err := tryTree(t, dir, cacheDir, "./a")
				if err != nil {
					t.Fatal(err)
				}
				return out, log
			})
			if len(got) != 1 || !strings.Contains(got[0], tc.want) {
				t.Fatalf("%s, c.go %q: got %q, want %q", run, tc.c, got, tc.want)
			}
		}
	}
}

// Whether a package reports its errors itself depends on the targets, so a run
// must not take what another run with other targets left in the cache.
func TestSyntaxErrorOutsideTargetsOtherTargets(t *testing.T) {
	for _, order := range [][]string{{"./...", "./a", "./..."}, {"./a", "./...", "./a"}} {
		dir, cacheDir := t.TempDir(), t.TempDir()
		writeTree(t, dir, map[string]string{
			"go.mod":       "module example.com/m\n\ngo 1.27\n",
			".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
			// testing makes both targets list cgo packages, and so read the same
			// settings of go, which are part of the cache keys.
			"a/a.go":      "package a\n\nimport (\n\t_ \"testing\"\n\n\t\"example.com/m/b\"\n)\n\nvar F = b.F\n",
			"b/b.go":      "package b\n\nfunc F( {}\n",
			"b/b_test.go": "package b\n",
		})
		for _, pattern := range order {
			got, _ := cachetest.Check(t, pattern, cacheDir, func(cacheDir string) ([]string, string) {
				out, log, err := tryTree(t, dir, cacheDir, pattern)
				if err != nil {
					t.Fatal(err)
				}
				return out, log
			})
			want := "b/b.go:3:9 golyze/syntax"
			if pattern == "./a" {
				want = "a/a.go:6:2 golyze/typecheck"
			}
			if len(got) != 1 || !strings.HasPrefix(got[0], want) {
				t.Fatalf("%v, %s: got %q, want %s", order, pattern, got, want)
			}
		}
	}
}

// Only the function bodies of mid use clock, and a later wave reads mid for
// use: it must still pass on that clock does not parse.
func TestSyntaxErrorTwoImportsDownCached(t *testing.T) {
	const (
		sound  = "package clock\n\nfunc Now() int { return 1 }\n"
		broken = "package clock\n\nfunc Now() int { return 1\n"
	)
	for _, patterns := range [][]string{{"./..."}, {"./use", "./mid"}} {
		dir, cacheDir := t.TempDir(), t.TempDir()
		writeTree(t, dir, map[string]string{
			"go.mod":       "module example.com/m\n\ngo 1.27\n",
			".golyze.yaml": "rules:\n  staticcheck/SA4000: error\n",
			"mid/mid.go":   "package mid\n\nimport \"example.com/m/clock\"\n\nfunc Stamp() int { return clock.Now() }\n",
			"use/use.go":   "package use\n\nimport \"example.com/m/mid\"\n\nvar F = mid.Stamp() == mid.Stamp()\n",
		})
		for _, clock := range []string{sound, broken, sound} {
			writeTree(t, dir, map[string]string{"clock/clock.go": clock})
			got, _ := cachetest.Check(t, "after the edit", cacheDir, func(cacheDir string) ([]string, string) {
				out, log, err := tryTree(t, dir, cacheDir, patterns...)
				if err != nil {
					t.Fatal(err)
				}
				return out, log
			})
			found := slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "use/use.go") })
			if found != (clock == sound) {
				t.Fatalf("%v, clock.go %q: got %q", patterns, clock, got)
			}
		}
	}
}

// How a package with tests passes on that one it imports does not parse must not
// depend on which packages the cache has. The one between is clock's only
// importer, and only in its function bodies.
func TestSyntaxErrorBelowAPackageWithTestsCached(t *testing.T) {
	const (
		sound  = "package clock\n\nfunc Now() int { return 1 }\n"
		broken = "package clock\n\nfunc Now() int { return 1\n"
	)
	tests := map[string]struct {
		files map[string]string
		first string // the target of a run before
	}{
		"a test": {files: map[string]string{"mid/mid_test.go": "package mid\n\nvar _ = Stamp()\n"}},
		// mid is computed in an earlier wave than its variant with the test.
		"a test that waits for another package": {files: map[string]string{
			"mid/mid_test.go": "package mid\n\nimport \"example.com/m/other\"\n\nvar _ = other.Stamp()\n",
			"other/other.go":  "package other\n\nimport \"example.com/m/clock\"\n\nfunc Stamp() int { return clock.Now() }\n",
		}},
		// The entry of mid has no import that only its function bodies use.
		"an entry of other targets": {files: map[string]string{"mid/mid_test.go": "package mid\n\nvar _ = Stamp()\n"}, first: "./top"},
		"tests that import each other": {files: map[string]string{
			"mid/mid_test.go":     "package mid\n\nimport \"example.com/m/other\"\n\nvar _ = other.Stamp()\n",
			"other/other.go":      "package other\n\nfunc Stamp() int { return 1 }\n",
			"other/other_test.go": "package other\n\nimport \"example.com/m/mid\"\n\nvar _ = mid.Stamp()\n",
		}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			dir, cacheDir := t.TempDir(), t.TempDir()
			writeTree(t, dir, map[string]string{
				"go.mod":         "module example.com/m\n\ngo 1.27\n",
				".golyze.yaml":   "extends: [golyze:recommended]\n",
				"clock/clock.go": sound,
				"mid/mid.go":     "package mid\n\nimport \"example.com/m/clock\"\n\nfunc Stamp() int { return clock.Now() }\n",
				"use/use.go":     "package use\n\nimport \"example.com/m/mid\"\n\nfunc Use() int { return mid.Stamp() }\n",
				"top/top.go":     "package top\n\nimport \"example.com/m/use\"\n\nfunc Top(x int) int {\n\tx = x\n\treturn x + use.Use()\n}\n",
			})
			writeTree(t, dir, tt.files)
			if tt.first != "" {
				if _, _, err := tryTree(t, dir, cacheDir, tt.first); err != nil {
					t.Fatal(err)
				}
			}
			for i, clock := range []string{sound, broken, broken + "\n", sound} {
				writeTree(t, dir, map[string]string{"clock/clock.go": clock})
				got, _ := cachetest.Check(t, fmt.Sprint("run ", i), cacheDir, func(cacheDir string) ([]string, string) {
					out, log, err := tryTree(t, dir, cacheDir, "./...")
					if err != nil {
						t.Fatal(err)
					}
					return out, log
				})
				found := slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "top/top.go") })
				if found != (clock == sound) {
					t.Errorf("run %d: got %q", i, got)
				}
			}
		})
	}
}
